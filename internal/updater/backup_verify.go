package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Names inside a pre-update backup.
const (
	backupDatabaseName = "mupibox.db"
	backupConfigName   = "config.json"
	// backupManifestName lists every file of the backup with its size and
	// SHA-256. Backup writes it last, after the files themselves are durable,
	// so a rollback can tell a complete backup from a damaged one before it
	// changes anything. Backups of earlier releases have no manifest.
	backupManifestName = "backup-manifest.json"
)

// backupManifestSchema only changes when older readers must refuse the
// backup; new optional fields do not need that.
const backupManifestSchema = 1

// restoreSpaceMargin is kept free on top of what a restore writes before it
// renames.
const restoreSpaceMargin = 8 << 20

// ErrBackupUnusable means the pre-update backup is missing, incomplete or
// damaged. Restoring it would not bring back a consistent state, and retrying
// cannot fix it. A read error is not ErrBackupUnusable: it says nothing about
// the content.
var ErrBackupUnusable = errors.New("pre-update backup is missing, incomplete or damaged")

// legacyDatabaseCheckTimeout bounds the integrity check of a backup without
// manifest. It has to fit into a boot confirmation run together with the
// restore.
const legacyDatabaseCheckTimeout = 20 * time.Second

// A backup that cannot be read is tried again a few times: an SD card can
// report a temporary error.
const backupReadAttempts = 3

var backupReadRetryDelay = time.Second

type backupManifest struct {
	Schema int `json:"schema"`
	// DatabaseAbsent: a database is configured but did not exist yet. Only a
	// first installation goes on with such a backup.
	DatabaseAbsent bool                   `json:"database_absent,omitempty"`
	Files          map[string]backupEntry `json:"files"`
}

type backupEntry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (m backupManifest) write(dir string) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return durableWriteFile(filepath.Join(dir, backupManifestName), data, 0640)
}

// readBackupManifest returns nil, nil for a backup without manifest.
func readBackupManifest(dir string) (*backupManifest, error) {
	f, err := openForCopy(filepath.Join(dir, backupManifestName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open backup manifest: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read backup manifest: %w", err)
	}
	var m backupManifest
	if err := json.Unmarshal(data, &m); err != nil || m.Schema != backupManifestSchema || m.Files == nil {
		return nil, fmt.Errorf("%w: invalid manifest", ErrBackupUnusable)
	}
	return &m, nil
}

// backupWithoutDatabase reports whether the backup records that there was no
// database when it was taken.
func backupWithoutDatabase(dir string) (bool, error) {
	m, err := readBackupManifest(dir)
	return m != nil && m.DatabaseAbsent, err
}

// CheckRestorable decides, before a rollback stops or changes anything,
// whether backupDir can be restored. With a manifest every file must match its
// size and checksum, and the database must be among them; its integrity was
// checked when the backup was taken. A backup without manifest (earlier
// releases) needs a database copy that passes the integrity check; releaseDirs
// are the releases that can run it.
//
// unverified is set if that check could not be completed: the backup can be
// restored, but the rollback must not be reported as a clean one.
//
// Errors, wrapped with details:
//   - ErrBackupUnusable: the content is missing or damaged.
//   - ErrInsufficientStorage: the restore would not fit on the card now.
//   - anything else: the backup could not be read (after a few attempts).
func CheckRestorable(ctx context.Context, paths PersistentPaths, backupDir string, releaseDirs ...string) (unverified string, err error) {
	removeRestoreLeftovers(paths)
	for attempt := 1; ; attempt++ {
		unverified, err = checkRestorableOnce(ctx, paths, backupDir, releaseDirs)
		if err == nil || errors.Is(err, ErrBackupUnusable) || errors.Is(err, ErrInsufficientStorage) || attempt == backupReadAttempts {
			return unverified, err
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(backupReadRetryDelay):
		}
	}
}

func checkRestorableOnce(ctx context.Context, paths PersistentPaths, backupDir string, releaseDirs []string) (unverified string, err error) {
	info, err := os.Stat(backupDir)
	if os.IsNotExist(err) || err == nil && !info.IsDir() {
		return "", fmt.Errorf("%w: %s is not a directory", ErrBackupUnusable, backupDir)
	}
	if err != nil {
		return "", fmt.Errorf("inspect backup: %w", err)
	}
	manifest, err := readBackupManifest(backupDir)
	if err != nil {
		return "", err
	}
	var size int64
	if manifest != nil {
		size, err = manifest.verify(paths, backupDir)
	} else {
		size, unverified, err = checkLegacyBackup(ctx, paths, backupDir, releaseDirs)
	}
	if err != nil {
		return "", err
	}
	if paths.Database == "" {
		return unverified, nil
	}
	free, _, err := fsUsage(filepath.Dir(paths.Database))
	if err != nil {
		return "", fmt.Errorf("check free storage for restore: %w", err)
	}
	if need := uint64(size) + restoreSpaceMargin; free < need {
		return "", fmt.Errorf("%w: restore needs %d MiB, %d MiB free", ErrInsufficientStorage, need>>20, free>>20)
	}
	return unverified, nil
}

// verify compares the backup with its manifest and returns the size of the
// top-level files (database, sidecars, config), which a restore writes next to
// the live ones.
func (m backupManifest) verify(paths PersistentPaths, dir string) (int64, error) {
	if paths.Database != "" && !m.DatabaseAbsent && m.Files[backupDatabaseName].Size <= 0 {
		return 0, fmt.Errorf("%w: the manifest has no database", ErrBackupUnusable)
	}
	var size int64
	var readErr error
	for rel, want := range m.Files {
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return 0, fmt.Errorf("%w: invalid manifest", ErrBackupUnusable)
		}
		got, err := hashBackupFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil && !errors.Is(err, ErrBackupUnusable) {
			readErr = fmt.Errorf("read backup: %w", err)
			continue // another file may be provably damaged
		}
		if err != nil || got != want {
			return 0, fmt.Errorf("%w: %s does not match the manifest", ErrBackupUnusable, rel)
		}
		if !strings.Contains(rel, "/") {
			size += got.Size
		}
	}
	// Restore would also copy a file the manifest does not know, for example
	// a journal that does not belong to this database.
	names := []string{backupConfigName, backupDatabaseName}
	for _, suffix := range sqliteSidecars {
		names = append(names, backupDatabaseName+suffix)
	}
	for _, name := range names {
		if _, listed := m.Files[name]; listed && !(m.DatabaseAbsent && name != backupConfigName) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return 0, fmt.Errorf("%w: unexpected %s", ErrBackupUnusable, name)
		} else if !os.IsNotExist(err) {
			readErr = fmt.Errorf("inspect backup: %w", err)
		}
	}
	return size, readErr
}

// checkLegacyBackup checks a backup without manifest. Its updater did not
// record what the files should look like, so the database has to speak for
// itself.
func checkLegacyBackup(ctx context.Context, paths PersistentPaths, dir string, releaseDirs []string) (size int64, unverified string, err error) {
	if paths.Database == "" {
		return 0, "", nil
	}
	database := filepath.Join(dir, backupDatabaseName)
	for _, suffix := range append([]string{""}, sqliteSidecars...) {
		// Reading all of it once separates read errors from a failed check.
		entry, err := hashBackupFile(database + suffix)
		if errors.Is(err, ErrBackupUnusable) || err == nil && entry.Size == 0 {
			if suffix == "" {
				return 0, "", fmt.Errorf("%w: database copy missing or empty", ErrBackupUnusable)
			}
			continue
		}
		if err != nil {
			return 0, "", fmt.Errorf("read backup: %w", err)
		}
		size += entry.Size
	}
	checkCtx, cancel := context.WithTimeout(ctx, legacyDatabaseCheckTimeout)
	defer cancel()
	if err := checkDatabase(checkCtx, database, releaseDirs...); errors.Is(err, ErrDatabaseCorrupt) {
		return 0, "", fmt.Errorf("%w: %v", ErrBackupUnusable, err)
	} else if err != nil {
		return size, err.Error(), nil
	}
	return size, "", nil
}

// hashBackupFile reads a file of the backup completely. A missing or irregular
// file is ErrBackupUnusable; any other error is a read error.
func hashBackupFile(path string) (backupEntry, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) || err == nil && !info.Mode().IsRegular() {
		return backupEntry{}, fmt.Errorf("%w: %s", ErrBackupUnusable, filepath.Base(path))
	}
	if err != nil {
		return backupEntry{}, err
	}
	f, err := openForCopy(path)
	if err != nil {
		return backupEntry{}, err
	}
	defer f.Close()
	return copyAndHash(io.Discard, f)
}

// restoreBackup is the restore both rollback paths use; a test seam for a
// restore that reports success but leaves different data behind.
var restoreBackup = Restore

// VerifyRestored checks after Restore that the database (with its
// sidecars) and the system config are byte-identical to the backup, and
// that no sidecar of the failed version is left. The Spotify directory is
// merged by Restore and therefore not compared.
func VerifyRestored(paths PersistentPaths, backupDir string) error {
	if paths.Database != "" {
		absent, err := backupWithoutDatabase(backupDir)
		if err != nil {
			return fmt.Errorf("restored database: %w", err)
		}
		if !absent {
			backupDB := filepath.Join(backupDir, backupDatabaseName)
			if _, err := os.Stat(backupDB); err != nil {
				return fmt.Errorf("restored database: %w", err)
			}
			for _, suffix := range append([]string{""}, sqliteSidecars...) {
				if err := sameFileContent(backupDB+suffix, paths.Database+suffix); err != nil {
					return fmt.Errorf("restored database%s: %w", suffix, err)
				}
			}
		}
	}
	if paths.SystemConfig != "" {
		if err := sameFileContent(filepath.Join(backupDir, backupConfigName), paths.SystemConfig); err != nil {
			return fmt.Errorf("restored system config: %w", err)
		}
	}
	return nil
}

// sameFileContent: both missing is equal; one missing or any difference is
// an error. Streams in fixed chunks, so a large database needs no memory.
func sameFileContent(want, got string) error {
	a, errA := os.Open(want)
	b, errB := os.Open(got)
	if a != nil {
		defer a.Close()
	}
	if b != nil {
		defer b.Close()
	}
	switch {
	case os.IsNotExist(errA) && os.IsNotExist(errB):
		return nil
	case os.IsNotExist(errA):
		return fmt.Errorf("%s exists but the backup has no copy", got)
	case errA != nil:
		return errA
	case errB != nil:
		return errB
	}
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		nA, readA := io.ReadFull(a, bufA)
		nB, readB := io.ReadFull(b, bufB)
		if nA != nB || !bytes.Equal(bufA[:nA], bufB[:nB]) {
			return fmt.Errorf("%s differs from the backup", got)
		}
		endA := readA == io.EOF || readA == io.ErrUnexpectedEOF
		endB := readB == io.EOF || readB == io.ErrUnexpectedEOF
		if readA != nil && !endA {
			return readA
		}
		if readB != nil && !endB {
			return readB
		}
		if endA || endB {
			if endA != endB {
				return fmt.Errorf("%s differs from the backup", got)
			}
			return nil
		}
	}
}
