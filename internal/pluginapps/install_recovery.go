package pluginapps

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// An update renames the installed app to <id>.previous and then the unpacked
// package to <id>. A power cut between the two, or while files are deleted,
// is repaired at the next start.
const (
	previousSuffix = ".previous"
	stagedPrefix   = ".install-"
	removedPrefix  = ".remove-"
)

// Recover finishes or reverts what a power cut interrupted. It runs before
// the first use of the installed apps.
func (m *Manager) Recover() {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(m.appsDir())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("CommunityApps: cannot check for interrupted installations: %v", err)
		}
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, stagedPrefix) || strings.HasPrefix(name, removedPrefix) {
			if err := os.RemoveAll(filepath.Join(m.appsDir(), name)); err != nil {
				log.Printf("CommunityApps: cannot delete leftover %s: %v", name, err)
			}
			continue
		}
		if id, ok := strings.CutSuffix(name, previousSuffix); ok && CheckID(id) {
			if err := m.recoverLocked(id); err != nil {
				log.Printf("CommunityApps: cannot recover %s: %v", id, err)
			}
		}
	}
}

// recoverLocked settles <id>.previous: the new version stays if it is usable,
// otherwise the old one returns, including a parent's block.
func (m *Manager) recoverLocked(id string) error {
	target := filepath.Join(m.appsDir(), id)
	old := target + previousSuffix
	if _, err := os.Lstat(old); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if app, err := m.Lookup(id); err == nil {
		if info, err := os.Lstat(filepath.Join(target, filepath.FromSlash(app.Entry))); err == nil && info.Mode().IsRegular() {
			return os.RemoveAll(old)
		}
	}
	// The new version never became complete.
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(old, target); err != nil {
		return err
	}
	log.Printf("CommunityApps: restored %s after an interrupted update", id)
	return syncDir(m.appsDir())
}

// syncTree writes an unpacked package to the storage. Without it the renamed
// directory could survive a power cut with empty files.
func syncTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Type().IsRegular() {
			return syncDir(path)
		}
		return nil
	})
}

// syncDir works for files, too.
func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
