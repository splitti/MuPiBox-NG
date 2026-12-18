package updater

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// PersistentPaths is what an update must preserve across an activation --
// CLAUDE.md's Pfadkonvention keeps all of this outside any release
// directory already, so activation itself can never touch it; this list
// exists only so a backup can be taken before a risky activation and
// restored if it fails. Regeneratable caches (artwork-cache, tts render
// cache, downloaded voice models) are deliberately excluded -- re-fetching
// or re-rendering them is cheap, backing them up is not (owner decision,
// this round).
type PersistentPaths struct {
	Database      string // e.g. /var/lib/mupibox-ng/mupibox.db
	SpotifyConfig string // e.g. /var/lib/mupibox-ng/spotify (directory)
	SystemConfig  string // e.g. /etc/mupibox-ng/config.json
}

// Backup copies the current persistent state into a fresh timestamped
// directory under backupRoot and returns that directory, so a failed
// activation can be rolled back to it. Mirrors the existing Admin
// backup/restore feature's approach (internal/server/maintenance.go's
// Store.Snapshot-before-restore pattern) rather than inventing a second
// one, just generalized to also cover Spotify/system config, not only
// the database.
func Backup(paths PersistentPaths, backupRoot string) (string, error) {
	dir := filepath.Join(backupRoot, "pre-update-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0750); err != nil {
		return "", err
	}
	if paths.Database != "" {
		if err := backupFile(paths.Database, filepath.Join(dir, "mupibox.db")); err != nil {
			return "", fmt.Errorf("backup database: %w", err)
		}
		// The backend is stopped before the backup, so SQLite normally leaves
		// no sidecar behind (the store uses the default rollback journal).
		// A sidecar that does exist belongs to the database state and must be
		// captured with it; a failed copy is an error, not best effort.
		for _, suffix := range sqliteSidecars {
			if err := backupFile(paths.Database+suffix, filepath.Join(dir, "mupibox.db"+suffix)); err != nil {
				return "", fmt.Errorf("backup database %s: %w", suffix, err)
			}
		}
	}
	if paths.SystemConfig != "" {
		if err := backupFile(paths.SystemConfig, filepath.Join(dir, "config.json")); err != nil {
			return "", fmt.Errorf("backup system config: %w", err)
		}
	}
	if paths.SpotifyConfig != "" {
		if err := copyDirIfExists(paths.SpotifyConfig, filepath.Join(dir, "spotify"), spotifyBackupSkip, backupFile); err != nil {
			return "", fmt.Errorf("backup spotify config: %w", err)
		}
	}
	// Make the directory entries themselves durable: a rollback after a power
	// cut must never find an empty or half-written backup (audit E1). The
	// manifest comes last, so it only exists for a complete backup.
	if err := fsyncTree(dir); err != nil {
		return "", fmt.Errorf("sync backup: %w", err)
	}
	if err := writeBackupManifest(dir); err != nil {
		return "", fmt.Errorf("write backup manifest: %w", err)
	}
	if err := fsyncTree(dir); err != nil {
		return "", fmt.Errorf("sync backup: %w", err)
	}
	if err := fsyncDir(backupRoot); err != nil {
		return "", fmt.Errorf("sync backup root: %w", err)
	}
	return dir, nil
}

// sqliteSidecars are the files SQLite keeps next to a database: -journal in
// the default rollback-journal mode, -wal/-shm in WAL mode.
var sqliteSidecars = []string{"-journal", "-wal", "-shm"}

// spotifyBackupSkip leaves the Soloist player's audio cache (--cache-dir,
// about 100 MB) out of every pre-update backup; it refills while playing.
// Restore merges into the live directory, so the cache stays in place.
var spotifyBackupSkip = map[string]bool{"soloist-cache": true}

// Restore reverses Backup -- used when activation, migration, service
// restart or the post-activation health check fails. Every file is written
// to a temporary sibling, synced and renamed into place, so an interrupted
// restore leaves either the old or the restored file, never a torn one; the
// backup itself is never modified and the restore can simply be repeated.
func Restore(paths PersistentPaths, backupDir string) error {
	if paths.Database != "" {
		backupDB := filepath.Join(backupDir, "mupibox.db")
		if _, err := os.Stat(backupDB); err == nil {
			// Drop every live sidecar first: a hot journal or WAL written by
			// the failed version would otherwise be replayed into the
			// restored database on the next open and corrupt it.
			for _, suffix := range sqliteSidecars {
				if err := durableRemoveFile(paths.Database + suffix); err != nil {
					return fmt.Errorf("remove database %s: %w", suffix, err)
				}
			}
			if err := restoreFile(backupDB, paths.Database); err != nil {
				return fmt.Errorf("restore database: %w", err)
			}
			for _, suffix := range sqliteSidecars {
				if err := restoreFile(backupDB+suffix, paths.Database+suffix); err != nil {
					return fmt.Errorf("restore database %s: %w", suffix, err)
				}
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect database backup: %w", err)
		}
	}
	if paths.SystemConfig != "" {
		if err := restoreFile(filepath.Join(backupDir, "config.json"), paths.SystemConfig); err != nil {
			return fmt.Errorf("restore system config: %w", err)
		}
	}
	if paths.SpotifyConfig != "" {
		if err := copyDirIfExists(filepath.Join(backupDir, "spotify"), paths.SpotifyConfig, nil, restoreFile); err != nil {
			return fmt.Errorf("restore spotify config: %w", err)
		}
	}
	return nil
}

// backupFile copies src (if it exists) to a new file dst with src's mode.
func backupFile(src, dst string) error {
	return durableStreamCopy(src, dst, nil)
}

// restoreFile replaces dst (if src exists) atomically. The restored file
// keeps the owner and mode of the file it replaces -- the updater runs as
// root, but the database belongs to the unprivileged mupibox user -- or,
// for a file that no longer exists, inherits the owner of its directory.
func restoreFile(src, dst string) error {
	ref, err := os.Stat(dst)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if ref, err = os.Stat(filepath.Dir(dst)); err != nil && !os.IsNotExist(err) {
			return err
		}
		if ref != nil {
			ref = fileOwnerOnly{ref}
		}
	}
	return durableStreamCopy(src, dst, ref)
}

// fileOwnerOnly reuses a directory's owner but not its (directory) mode.
type fileOwnerOnly struct{ os.FileInfo }

// durableStreamCopy copies src to a temporary sibling of dst, applies the
// owner/mode of ref (src's mode when ref is nil), fsyncs, checks Close and
// renames onto dst, then fsyncs dst's directory. A missing src is a no-op.
// Unlike durableCopyFile it streams and accepts empty files (an empty
// sidecar or Spotify file is valid state).
func durableStreamCopy(src, dst string, ref os.FileInfo) error {
	in, err := os.Open(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	out, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	mode := info.Mode().Perm()
	if ref != nil {
		if _, ownerOnly := ref.(fileOwnerOnly); !ownerOnly {
			mode = ref.Mode().Perm()
		}
		if st, ok := ref.Sys().(*syscall.Stat_t); ok {
			if err := out.Chown(int(st.Uid), int(st.Gid)); err != nil && !errors.Is(err, fs.ErrPermission) {
				out.Close()
				return err
			}
		}
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return fsyncDir(dir)
}

// fsyncTree fsyncs every directory below root (files are synced on write).
func fsyncTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return fsyncDir(path)
		}
		return nil
	})
}

// copyDirIfExists copies src recursively with copyFile; skip names top-level
// entries of src that are left out. Symlinks are not followed or copied.
func copyDirIfExists(src, dst string, skip map[string]bool, copyFile func(src, dst string) error) error {
	info, err := os.Stat(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if skip[strings.Split(filepath.ToSlash(relative), "/")[0]] {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0750)
		}
		if !entry.Type().IsRegular() {
			return nil // sockets, symlinks: not configuration content
		}
		return copyFile(path, target)
	})
}
