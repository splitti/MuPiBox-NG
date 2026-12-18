package updater

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// backupManifestName lists every file of a pre-update backup with its size.
// Backup writes it last, after the files themselves are durable, so a
// rollback can tell a complete backup from a damaged or truncated one
// before it changes anything. Backups of earlier releases have no manifest.
const backupManifestName = "backup-manifest.json"

const backupManifestSchema = 1

// restoreSpaceMargin is kept free on top of the largest file a restore
// writes: Restore copies to a temporary sibling before it renames.
const restoreSpaceMargin = 8 << 20

// ErrBackupUnusable means the pre-update backup is missing or incomplete.
// Restoring it would not bring back a consistent state, and retrying
// cannot fix it.
var ErrBackupUnusable = errors.New("pre-update backup is missing or incomplete")

type backupManifest struct {
	Schema int              `json:"schema"`
	Files  map[string]int64 `json:"files"`
}

func writeBackupManifest(dir string) error {
	m := backupManifest{Schema: backupManifestSchema, Files: map[string]int64{}}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == backupManifestName {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		m.Files[filepath.ToSlash(rel)] = info.Size()
		return nil
	})
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return durableWriteFile(filepath.Join(dir, backupManifestName), data, 0640)
}

// CheckRestorable decides, before a rollback stops or changes anything,
// whether backupDir can be restored:
//   - ErrBackupUnusable: the backup is missing or does not match its
//     manifest (or, for a backup without manifest, lacks the database).
//   - ErrInsufficientStorage: the restore would not fit on the card now.
//
// Both are wrapped with details.
func CheckRestorable(paths PersistentPaths, backupDir string) error {
	info, err := os.Stat(backupDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrBackupUnusable, backupDir)
	}
	sizes := map[string]int64{}
	data, err := os.ReadFile(filepath.Join(backupDir, backupManifestName))
	switch {
	case err == nil:
		var m backupManifest
		if err := json.Unmarshal(data, &m); err != nil || m.Schema != backupManifestSchema || m.Files == nil {
			return fmt.Errorf("%w: unreadable manifest", ErrBackupUnusable)
		}
		for rel, size := range m.Files {
			st, err := os.Stat(filepath.Join(backupDir, filepath.FromSlash(rel)))
			if err != nil || !st.Mode().IsRegular() || st.Size() != size {
				return fmt.Errorf("%w: %s does not match the manifest", ErrBackupUnusable, rel)
			}
			sizes[rel] = size
		}
	case os.IsNotExist(err):
		// Backup of an earlier release: the database is the part that must
		// come back, and the backend always has one when an update runs.
		if paths.Database != "" {
			st, err := os.Stat(filepath.Join(backupDir, "mupibox.db"))
			if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				return fmt.Errorf("%w: database copy missing or empty", ErrBackupUnusable)
			}
			sizes["mupibox.db"] = st.Size()
		}
	default:
		return fmt.Errorf("%w: read manifest: %v", ErrBackupUnusable, err)
	}
	if paths.Database == "" {
		return nil
	}
	var largest int64
	for rel, size := range sizes {
		// Top-level files (database, sidecars, config) are the large ones.
		if filepath.Dir(rel) == "." && size > largest {
			largest = size
		}
	}
	free, _, err := fsUsage(filepath.Dir(paths.Database))
	if err != nil {
		return fmt.Errorf("check free storage for restore: %w", err)
	}
	if need := uint64(largest) + restoreSpaceMargin; free < need {
		return fmt.Errorf("%w: restore needs %d MiB, %d MiB free", ErrInsufficientStorage, need>>20, free>>20)
	}
	return nil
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
		backupDB := filepath.Join(backupDir, "mupibox.db")
		if _, err := os.Stat(backupDB); err == nil {
			if err := sameFileContent(backupDB, paths.Database); err != nil {
				return fmt.Errorf("restored database: %w", err)
			}
			for _, suffix := range sqliteSidecars {
				if err := sameFileContent(backupDB+suffix, paths.Database+suffix); err != nil {
					return fmt.Errorf("restored database %s: %w", suffix, err)
				}
			}
		}
	}
	if paths.SystemConfig != "" {
		if err := sameFileContent(filepath.Join(backupDir, "config.json"), paths.SystemConfig); err != nil {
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
