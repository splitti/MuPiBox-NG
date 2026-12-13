package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

// The NAS index snapshot makes a boot independent of the walk duration: the
// folders of the last complete scan of each NAS media path are published as
// soon as the share is mounted (see library.LoadFolderSnapshot).
const nasIndexSnapshotPrefix = "nas-index-"

func (a *API) nasIndexSnapshotPath(sourceRef string) string {
	if a == nil || strings.TrimSpace(a.NASIndexDir) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(sourceRef))
	return filepath.Join(a.NASIndexDir, nasIndexSnapshotPrefix+hex.EncodeToString(sum[:8])+".gob")
}

// nasSourceRoot is the canonical directory a scan of the source would walk.
func nasSourceRoot(mountID, relative string) (string, error) {
	root, err := nasPathWithinMount(mountID, relative)
	if err != nil {
		return "", err
	}
	if root, err = filepath.Abs(root); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

// publishedSourceFolders returns the published folders of one source by ID.
func (a *API) publishedSourceFolders(sourceRef string) map[string]library.Folder {
	folders := map[string]library.Folder{}
	if lib := a.librarySnapshot(); lib != nil && sourceRef != "" {
		for _, folder := range lib.Folders {
			if folder.Source == sourceRef {
				folders[folder.ID] = folder
			}
		}
	}
	return folders
}

// publishNASIndexSnapshots publishes the saved index of every mounted media
// path whose folders are not published yet (i.e. after a boot or remount).
func (a *API) publishNASIndexSnapshots(mounts []store.NASMount, partial *nasPartialPublisher) {
	for _, mount := range mounts {
		if mounted, _ := connectivity.NASMounted(mount.ID); !mount.Enabled || !mounted {
			continue
		}
		for _, relative := range mount.MediaPaths {
			ref, err := store.NASSourceRef(mount.ID, relative)
			path := a.nasIndexSnapshotPath(ref)
			if err != nil || path == "" || len(a.publishedSourceFolders(ref)) > 0 {
				continue
			}
			root, err := nasSourceRoot(mount.ID, relative)
			if err != nil {
				continue
			}
			started := time.Now()
			folders, err := library.LoadFolderSnapshot(path, ref, root)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					log.Printf("NAS %s: index snapshot %q not used: %v", mount.ID, relative, err)
				}
				continue
			}
			partial.add([]string{root}, folders)
			log.Printf("NAS %s: published index snapshot %q (%d folders) in %s", mount.ID, relative, len(folders), time.Since(started).Round(time.Millisecond))
		}
	}
}

func (a *API) saveNASIndexSnapshot(sourceRef string, scanned *library.Library) {
	path := a.nasIndexSnapshotPath(sourceRef)
	if path == "" || scanned == nil || len(scanned.Roots) == 0 {
		return
	}
	started := time.Now()
	written, err := library.SaveFolderSnapshot(path, sourceRef, scanned.Roots[0], scanned.Folders)
	if err != nil {
		log.Printf("NAS: saving index snapshot failed: %v", err)
	} else if written {
		log.Printf("NAS: index snapshot saved (%d folders) in %s", len(scanned.Folders), time.Since(started).Round(time.Millisecond))
	}
}

// removeStaleNASIndexSnapshots deletes snapshots of media paths that are no
// longer configured; unmounted but configured sources keep theirs.
func (a *API) removeStaleNASIndexSnapshots(mounts []store.NASMount) {
	if a == nil || strings.TrimSpace(a.NASIndexDir) == "" {
		return
	}
	keep := map[string]bool{}
	for _, mount := range mounts {
		for _, relative := range mount.MediaPaths {
			if ref, err := store.NASSourceRef(mount.ID, relative); err == nil {
				keep[filepath.Base(a.nasIndexSnapshotPath(ref))] = true
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(a.NASIndexDir, nasIndexSnapshotPrefix+"*.gob"))
	for _, path := range matches {
		if !keep[filepath.Base(path)] {
			_ = os.Remove(path)
			_ = os.Remove(path + ".sum")
		}
	}
}
