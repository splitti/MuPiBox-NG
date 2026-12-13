package updater

// Audit E2: pre-update backups (Backup) used to accumulate forever under
// the backup root -- one copy of the database, config.json and the Spotify
// configuration per installed update. PruneUpdateBackups keeps the newest
// few and follows the same safety contract as PruneOldReleases:
//
//   - It runs only after a successful boot confirmation (one call site in
//     runAwaiting) and re-checks pending.json itself: while any update or
//     rollback cycle is open, nothing is removed, and the backup a pending
//     marker references is never a candidate.
//   - Only real directories named exactly pre-update-YYYYMMDD-HHMMSS (the
//     name Backup creates) are considered. Admin backups, manual copies,
//     legacy *.db files, symlinks and anything else are never touched.
//   - Any ambiguity aborts with nothing removed.

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// KeepUpdateBackups is how many pre-update backups survive a prune.
const KeepUpdateBackups = 3

var updateBackupName = regexp.MustCompile(`^pre-update-[0-9]{8}-[0-9]{6}$`)

// PruneUpdateBackups removes all but the newest keep pre-update backups
// below backupRoot and returns the removed directory names.
func (l Layout) PruneUpdateBackups(backupRoot string, keep int) []string {
	if backupRoot == "" || keep < 1 {
		return nil
	}
	marker, err := l.ReadPendingMarker()
	if err != nil || marker != nil {
		if err != nil {
			log.Printf("update backup prune skipped: cannot read pending marker: %v", err)
		}
		return nil
	}
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("update backup prune skipped: %v", err)
		}
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !updateBackupName.MatchString(entry.Name()) || entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		names = append(names, entry.Name())
	}
	if len(names) <= keep {
		return nil
	}
	// The timestamp format sorts lexically in chronological order.
	sort.Strings(names)
	var removed []string
	for _, name := range names[:len(names)-keep] {
		path := filepath.Join(backupRoot, name)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			log.Printf("update backup prune: could not remove %s: %v", path, err)
			continue
		}
		removed = append(removed, name)
	}
	if len(removed) > 0 {
		_ = fsyncDir(backupRoot)
		log.Printf("update backup prune: removed %d old pre-update backups, kept the newest %d", len(removed), keep)
	}
	return removed
}
