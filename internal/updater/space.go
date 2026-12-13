package updater

// Audit E3: an update needs room for the downloaded archive, the extracted
// release and the pre-update backup at the same time. Without a pre-check a
// nearly full SD card failed somewhere in the middle with a low-level I/O
// error. checkUpdateSpace estimates the need before anything is written and
// refuses with one understandable message.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// updateSpaceReserve stays free after the update so the database, logs and
// the running system can still write.
const updateSpaceReserve = 64 << 20

// minReleaseEstimate is used when the size of the active release cannot be
// measured (first install, unexpected layout).
const minReleaseEstimate = 160 << 20

// ErrInsufficientStorage is returned (wrapped) when an update would not fit.
var ErrInsufficientStorage = errors.New("not enough free storage for the update")

// fsUsage reports free bytes and the device id of the filesystem holding path.
var fsUsage = func(path string) (free uint64, device uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fmt.Errorf("no device information for %s", path)
	}
	return uint64(st.Bavail) * uint64(st.Bsize), uint64(sys.Dev), nil
}

// treeSize sums regular file sizes below root, leaving out top-level names in
// skip. A missing root counts as zero.
func treeSize(root string, skip map[string]bool) (uint64, error) {
	var total uint64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if rel, _ := filepath.Rel(root, path); skip[rel] {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			total += uint64(info.Size())
		}
		return nil
	})
	return total, err
}

// existingParent returns path or its closest existing ancestor.
func existingParent(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// checkUpdateSpace estimates the space an update needs and compares it with
// the free space of the release and backup filesystems (summed when both
// live on the same filesystem, as on a standard DietPi SD card).
func (e *Engine) checkUpdateSpace() error {
	release := uint64(0)
	if target, err := filepath.EvalSymlinks(e.Layout.CurrentLink()); err == nil {
		release, _ = treeSize(target, nil)
	}
	if release < minReleaseEstimate {
		release = minReleaseEstimate
	}
	// The compressed archive is smaller than the extracted release; using
	// the extracted size for it errs on the safe side. A new release may be
	// somewhat larger than the active one, hence the 25 % margin.
	releaseNeed := release + release + release/4

	var backupNeed uint64
	if e.Paths.Database != "" {
		for _, suffix := range append([]string{""}, sqliteSidecars...) {
			if info, err := os.Stat(e.Paths.Database + suffix); err == nil {
				backupNeed += uint64(info.Size())
			}
		}
	}
	if e.Paths.SystemConfig != "" {
		if info, err := os.Stat(e.Paths.SystemConfig); err == nil {
			backupNeed += uint64(info.Size())
		}
	}
	if e.Paths.SpotifyConfig != "" {
		size, err := treeSize(e.Paths.SpotifyConfig, spotifyBackupSkip)
		if err != nil {
			return fmt.Errorf("measure Spotify configuration: %w", err)
		}
		backupNeed += size
	}

	needs := map[uint64]uint64{}
	frees := map[uint64]uint64{}
	paths := map[uint64]string{}
	add := func(path string, need uint64) error {
		free, device, err := fsUsage(existingParent(path))
		if err != nil {
			return fmt.Errorf("check free storage for %s: %w", path, err)
		}
		needs[device] += need
		frees[device] = free
		if _, ok := paths[device]; !ok {
			paths[device] = path
		}
		return nil
	}
	if err := add(e.Layout.Root, releaseNeed); err != nil {
		return err
	}
	if e.BackupRoot != "" && backupNeed > 0 {
		if err := add(e.BackupRoot, backupNeed); err != nil {
			return err
		}
	}
	for device, need := range needs {
		need += updateSpaceReserve
		if free := frees[device]; free < need {
			return fmt.Errorf("%w: about %d MB needed, %d MB free on %s. Free up storage (for example media, recordings or old backups) and try again",
				ErrInsufficientStorage, mib(need), mib(free), paths[device])
		}
	}
	return nil
}

func mib(bytes uint64) uint64 { return (bytes + (1<<20 - 1)) >> 20 }
