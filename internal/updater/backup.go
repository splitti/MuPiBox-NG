package updater

import (
	"crypto/sha256"
	"encoding/hex"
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
	dir, err := newBackupDir(backupRoot)
	if err != nil {
		return "", err
	}
	manifest := backupManifest{Schema: backupManifestSchema, Files: map[string]backupEntry{}}
	// Size and checksum are taken from the bytes read from the source, so a
	// copy that is damaged later is recognized.
	backupFile := func(src, dst string) error {
		staged, err := stageCopy(src, dst, nil)
		if err != nil || staged == nil {
			return err
		}
		defer staged.discard()
		if err := staged.commit(); err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, dst)
		if err != nil {
			return err
		}
		manifest.Files[filepath.ToSlash(rel)] = staged.entry
		return nil
	}
	if paths.Database != "" {
		if err := backupFile(paths.Database, filepath.Join(dir, backupDatabaseName)); err != nil {
			return "", fmt.Errorf("backup database: %w", err)
		}
		if _, ok := manifest.Files[backupDatabaseName]; !ok {
			// Recorded instead of left out: a backup without a database must
			// never look complete by accident. Whether it is acceptable is
			// the caller's decision (first installation only).
			manifest.DatabaseAbsent = true
		} else {
			// The backend is stopped before the backup, so SQLite normally
			// leaves no sidecar behind (the store uses the default rollback
			// journal). A sidecar that does exist belongs to the database
			// state and must be captured with it; a failed copy is an error,
			// not best effort.
			for _, suffix := range sqliteSidecars {
				if err := backupFile(paths.Database+suffix, filepath.Join(dir, backupDatabaseName+suffix)); err != nil {
					return "", fmt.Errorf("backup database %s: %w", suffix, err)
				}
			}
		}
	}
	if paths.SystemConfig != "" {
		if err := backupFile(paths.SystemConfig, filepath.Join(dir, backupConfigName)); err != nil {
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
	if err := manifest.write(dir); err != nil {
		return "", fmt.Errorf("write backup manifest: %w", err)
	}
	if err := fsyncDir(backupRoot); err != nil {
		return "", fmt.Errorf("sync backup root: %w", err)
	}
	return dir, nil
}

// newBackupDir creates a directory no other backup uses: two backups within a
// second must not end up in one, mixed or deleted together. The later one takes
// the next free second, so the name keeps the format PruneUpdateBackups knows.
func newBackupDir(backupRoot string) (string, error) {
	if err := os.MkdirAll(backupRoot, 0750); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	for n := 0; ; n++ {
		dir := filepath.Join(backupRoot, "pre-update-"+now.Add(time.Duration(n)*time.Second).Format("20060102-150405"))
		err := os.Mkdir(dir, 0750)
		if err == nil {
			return dir, nil
		}
		if !os.IsExist(err) || n == 60 {
			return "", err
		}
	}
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
//
// A missing database copy is an error unless the backup records that there
// was no database.
func Restore(paths PersistentPaths, backupDir string) error {
	if paths.Database != "" {
		absent, err := backupWithoutDatabase(backupDir)
		if err != nil {
			return fmt.Errorf("inspect database backup: %w", err)
		}
		if !absent {
			if err := restoreDatabase(filepath.Join(backupDir, backupDatabaseName), paths.Database); err != nil {
				return fmt.Errorf("restore database: %w", err)
			}
		}
	}
	if paths.SystemConfig != "" {
		if err := restoreFile(filepath.Join(backupDir, backupConfigName), paths.SystemConfig); err != nil {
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

// restoreDatabase replaces the database and its sidecars. Everything is read
// from the backup first: a copy that cannot be read or written leaves the live
// database and its journal as they are.
func restoreDatabase(backupDB, liveDB string) error {
	var staged []*stagedCopy
	defer func() {
		for _, s := range staged {
			s.discard()
		}
	}()
	for _, suffix := range append([]string{""}, sqliteSidecars...) {
		ref, err := restoredFileOwner(liveDB + suffix)
		if err != nil {
			return err
		}
		s, err := stageCopy(backupDB+suffix, liveDB+suffix, ref)
		if err != nil {
			return err
		}
		if s != nil {
			staged = append(staged, s)
		} else if suffix == "" {
			return errors.New("the backup has no database copy")
		}
	}
	// Drop every live sidecar first: a hot journal or WAL written by the
	// failed version would otherwise be replayed into the restored database
	// on the next open and corrupt it.
	for _, suffix := range sqliteSidecars {
		if err := durableRemoveFile(liveDB + suffix); err != nil {
			return fmt.Errorf("remove %s: %w", suffix, err)
		}
	}
	for _, s := range staged {
		if err := s.commit(); err != nil {
			return err
		}
	}
	return nil
}

// restoreFile replaces dst (if src exists) atomically.
func restoreFile(src, dst string) error {
	ref, err := restoredFileOwner(dst)
	if err != nil {
		return err
	}
	staged, err := stageCopy(src, dst, ref)
	if err != nil || staged == nil {
		return err
	}
	defer staged.discard()
	return staged.commit()
}

// restoredFileOwner: a restored file keeps the owner and mode of the file it
// replaces -- the updater runs as root, but the database belongs to the
// unprivileged mupibox user -- or, for a file that no longer exists, inherits
// the owner of its directory.
func restoredFileOwner(dst string) (os.FileInfo, error) {
	ref, err := os.Stat(dst)
	if err == nil {
		return ref, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	ref, err = os.Stat(filepath.Dir(dst))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fileOwnerOnly{ref}, nil
}

// fileOwnerOnly reuses a directory's owner but not its (directory) mode.
type fileOwnerOnly struct{ os.FileInfo }

// stagedCopy is a complete, synced copy next to its destination. commit
// renames it into place; discard removes it and does nothing after a commit.
type stagedCopy struct {
	tmp, dst string
	entry    backupEntry
}

func (c *stagedCopy) commit() error {
	if err := os.Rename(c.tmp, c.dst); err != nil {
		return err
	}
	return fsyncDir(filepath.Dir(c.dst))
}

func (c *stagedCopy) discard() { _ = os.Remove(c.tmp) }

// removeRestoreLeftovers deletes the temporary copies a power cut during an
// earlier restore left next to the live files. They would count against the
// free space the next attempt needs.
func removeRestoreLeftovers(paths PersistentPaths) {
	for _, live := range []string{paths.Database, paths.SystemConfig} {
		if live == "" {
			continue
		}
		names := []string{live}
		if live == paths.Database {
			for _, suffix := range sqliteSidecars {
				names = append(names, live+suffix)
			}
		}
		for _, name := range names {
			leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(name), "."+filepath.Base(name)+".tmp-*"))
			for _, path := range leftovers {
				_ = os.Remove(path)
			}
		}
	}
}

// openForCopy opens the files of a backup and their sources; a test seam for
// read errors.
var openForCopy = os.Open

// stageCopy copies src to a temporary sibling of dst, applies the owner/mode
// of ref (src's mode when ref is nil), fsyncs and checks Close. A missing src
// gives nil, nil; every other problem is an error. Unlike durableCopyFile it
// streams and accepts empty files (an empty sidecar or Spotify file is valid
// state).
func stageCopy(src, dst string, ref os.FileInfo) (*stagedCopy, error) {
	in, err := openForCopy(src)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", src)
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return nil, err
	}
	staged := &stagedCopy{tmp: out.Name(), dst: dst}
	fail := func(err error) (*stagedCopy, error) {
		out.Close()
		staged.discard()
		return nil, err
	}
	mode := info.Mode().Perm()
	if ref != nil {
		if _, ownerOnly := ref.(fileOwnerOnly); !ownerOnly {
			mode = ref.Mode().Perm()
		}
		if st, ok := ref.Sys().(*syscall.Stat_t); ok {
			if err := out.Chown(int(st.Uid), int(st.Gid)); err != nil && !errors.Is(err, fs.ErrPermission) {
				return fail(err)
			}
		}
	}
	if err := out.Chmod(mode); err != nil {
		return fail(err)
	}
	if staged.entry, err = copyAndHash(out, in); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		return fail(err)
	}
	return staged, nil
}

func copyAndHash(dst io.Writer, src io.Reader) (backupEntry, error) {
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(dst, sum), src)
	return backupEntry{Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}, err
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
