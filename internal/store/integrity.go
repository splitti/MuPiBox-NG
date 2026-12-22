package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ErrDatabaseCorrupt means a database file was read and is damaged.
var ErrDatabaseCorrupt = errors.New("database is damaged")

// CheckDatabaseFile checks a database file nobody writes to, such as a backup
// copy. The result is nil (intact), ErrDatabaseCorrupt, or another error if the
// check could not be completed. The file and its sidecars are never changed: a
// copy with a journal or WAL is recovered and checked in a temporary directory
// next to it.
func CheckDatabaseFile(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if info.Size() == 0 {
		return fmt.Errorf("%w: empty file", ErrDatabaseCorrupt)
	}
	// immutable: no locks, no recovery, no new files.
	query := "mode=ro&immutable=1"
	var sidecars []string
	for _, suffix := range []string{"-journal", "-wal"} {
		st, err := os.Stat(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && st.Size() > 0 {
			sidecars = append(sidecars, suffix)
		}
	}
	if len(sidecars) > 0 {
		dir, err := os.MkdirTemp(filepath.Dir(path), ".database-check-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		target := filepath.Join(dir, "check.db")
		for _, suffix := range append([]string{""}, sidecars...) {
			if err := copyPlainFile(path+suffix, target+suffix); err != nil {
				return err
			}
		}
		path, query = target, "mode=rw"
	}
	uri, err := sqliteFileURI(path, query)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite3", uri)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	findings, err := integrityFindings(ctx, db)
	if err != nil {
		return classifySQLiteError(err)
	}
	if len(findings) > 0 {
		return fmt.Errorf("%w: %s", ErrDatabaseCorrupt, strings.Join(findings, "; "))
	}
	var objects int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&objects); err != nil {
		return classifySQLiteError(err)
	}
	if objects == 0 {
		return fmt.Errorf("%w: no tables", ErrDatabaseCorrupt)
	}
	return nil
}

func integrityFindings(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check(5)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var findings []string
	answered := false
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		answered = true
		if line != "ok" {
			findings = append(findings, strings.Join(strings.Fields(line), " "))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !answered {
		return nil, errors.New("integrity check gave no answer")
	}
	return findings, nil
}

func copyPlainFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func sqliteFileURI(path, query string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path = filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" && path[0] != '/' {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: query}
	return uri.String(), nil
}
