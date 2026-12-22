package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// snapshotDir returns every file of dir with its content.
func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

// filledDatabase returns a closed MuPiBox database with a few hundred rows.
func filledDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mupibox.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if _, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,'2026-01-01T00:00:00Z')`, "test."+strings.Repeat("k", i%7)+string(rune('a'+i%26))+strings.Repeat("x", i), strings.Repeat("v", 400)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// copyDuringTransaction copies database and sidecars while a large
// transaction is open: what a killed backend leaves behind.
func copyDuringTransaction(t *testing.T, mode string) string {
	t.Helper()
	path := filledDatabase(t)
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{"PRAGMA journal_mode=" + mode, "PRAGMA cache_size=2", "BEGIN", "UPDATE settings SET value=value||value", "DELETE FROM settings WHERE rowid%3=0"} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for _, suffix := range []string{"", "-journal", "-wal"} {
		if err := copyPlainFile(path+suffix, filepath.Join(dir, "mupibox.db"+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "mupibox.db")
}

func TestCheckDatabaseFile(t *testing.T) {
	ctx := context.Background()
	damage := func(change func([]byte) []byte) func(*testing.T) string {
		return func(t *testing.T) string {
			path := filledDatabase(t)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, change(data), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}
	}
	for name, tc := range map[string]struct {
		make    func(*testing.T) string
		corrupt bool
	}{
		"intact":      {make: filledDatabase},
		"hot journal": {make: func(t *testing.T) string { return copyDuringTransaction(t, "DELETE") }},
		"WAL":         {make: func(t *testing.T) string { return copyDuringTransaction(t, "WAL") }},
		"same size, damaged pages": {corrupt: true, make: damage(func(data []byte) []byte {
			for i := len(data) / 2; i < len(data)/2+8192; i++ {
				data[i] = 0xA5
			}
			return data
		})},
		"truncated":   {corrupt: true, make: damage(func(data []byte) []byte { return data[:len(data)/2] })},
		"empty":       {corrupt: true, make: damage(func([]byte) []byte { return nil })},
		"no database": {corrupt: true, make: damage(func([]byte) []byte { return []byte(strings.Repeat("text ", 2000)) })},
		"no tables": {corrupt: true, make: func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "mupibox.db")
			db, err := sql.Open("sqlite3", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TABLE a(b); DROP TABLE a"); err != nil {
				t.Fatal(err)
			}
			return path
		}},
	} {
		t.Run(name, func(t *testing.T) {
			path := tc.make(t)
			if name == "hot journal" || name == "WAL" {
				suffix := map[string]string{"hot journal": "-journal", "WAL": "-wal"}[name]
				if st, err := os.Stat(path + suffix); err != nil || st.Size() == 0 {
					t.Fatalf("test database has no %s: %v", suffix, err)
				}
			}
			before := snapshotDir(t, filepath.Dir(path))
			err := CheckDatabaseFile(ctx, path)
			if tc.corrupt != errors.Is(err, ErrDatabaseCorrupt) || !tc.corrupt && err != nil {
				t.Fatalf("corrupt=%v, got %v", tc.corrupt, err)
			}
			if after := snapshotDir(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
				t.Fatal("the check changed the backup directory")
			}
		})
	}
	if err := CheckDatabaseFile(ctx, filepath.Join(t.TempDir(), "gone.db")); err == nil || errors.Is(err, ErrDatabaseCorrupt) {
		t.Fatalf("a missing file is not a damaged one: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := CheckDatabaseFile(canceled, filledDatabase(t)); err == nil || errors.Is(err, ErrDatabaseCorrupt) {
		t.Fatalf("an interrupted check is not a damaged database: %v", err)
	}
}
