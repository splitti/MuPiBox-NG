package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

const galleryLocalFoldersKey = "gallery.local_folders"

// GalleryLocalFolders is stored separately from box.settings so changes to
// ordinary admin settings cannot overwrite a just-saved photo selection.
type GalleryLocalFolders struct {
	Configured bool     `json:"configured"`
	Paths      []string `json:"paths"`
}

func normalizeGalleryLocalFolders(paths []string) ([]string, error) {
	if len(paths) > 150 {
		return nil, errors.New("too many local gallery folders (maximum 150)")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if len(path) > 512 || path == "." || strings.HasPrefix(path, "/") ||
			(strings.Contains(path, "\\") || strings.ContainsRune(path, 0)) {
			return nil, errors.New("invalid local gallery folder")
		}
		if path != "" {
			for _, part := range strings.Split(path, "/") {
				if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") ||
					strings.TrimSpace(part) != part {
					return nil, errors.New("unsafe local gallery folder")
				}
			}
		}
		if !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) LoadGalleryLocalFolders() (GalleryLocalFolders, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", galleryLocalFoldersKey).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return GalleryLocalFolders{}, nil
		}
		return GalleryLocalFolders{}, err
	}
	var selection GalleryLocalFolders
	if err := json.Unmarshal([]byte(raw), &selection); err != nil {
		return GalleryLocalFolders{}, err
	}
	if !selection.Configured {
		return GalleryLocalFolders{}, nil
	}
	paths, err := normalizeGalleryLocalFolders(selection.Paths)
	if err != nil {
		return GalleryLocalFolders{}, err
	}
	selection.Paths = paths
	return selection, nil
}

func (s *Store) SaveGalleryLocalFolders(paths []string) (GalleryLocalFolders, error) {
	result, err := normalizeGalleryLocalFolders(paths)
	if err != nil {
		return GalleryLocalFolders{}, err
	}
	config := GalleryLocalFolders{Configured: true, Paths: result}
	return config, s.saveStructSetting(galleryLocalFoldersKey, config)
}

// ValidateGalleryLocalFolders is shared with the admin request handler so
// rejected paths never reach filesystem checks or persistence.
func ValidateGalleryLocalFolders(paths []string) error {
	_, err := normalizeGalleryLocalFolders(paths)
	return err
}
