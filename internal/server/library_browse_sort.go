package server

import (
	"sort"

	"mupibox/internal/library"
)

// newestLibraryFolderModification returns the latest scanned audio file mtime
// beneath a folder. A missing timestamp remains unknown, not "now".
func newestLibraryFolderModification(folders []library.Folder) string {
	var newest string
	for _, folder := range folders {
		if folder.ModifiedAt > newest {
			newest = folder.ModifiedAt
		}
	}
	return newest
}

// sortLibraryBrowseItems only reorders an explicit row sort. The default
// manual mode preserves provider order (which is naturally sorted by path).
// File-date sorting is based on scanned file mtimes, not publication dates.
func sortLibraryBrowseItems(items []nasBrowseItem, mode string) {
	switch mode {
	case "alpha_asc", "numeric_asc":
		sort.SliceStable(items, func(i, j int) bool {
			return library.NaturalLess(items[i].Name, items[j].Name)
		})
	case "alpha_desc", "numeric_desc":
		sort.SliceStable(items, func(i, j int) bool {
			return library.NaturalLess(items[j].Name, items[i].Name)
		})
	case "date_asc", "date_desc":
		sort.SliceStable(items, func(i, j int) bool {
			a, b := items[i].ModifiedAt, items[j].ModifiedAt
			if a == "" {
				return false
			}
			if b == "" {
				return true
			}
			if mode == "date_desc" {
				return a > b
			}
			return a < b
		})
	}
}
