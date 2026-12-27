package pluginapps

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Presentation is trusted host configuration, never writable through the
// untrusted application storage bridge. It survives app updates/removal.
type Presentation struct {
	Category       string `json:"category"`
	ShowBackButton bool   `json:"showBackButton"`
	ShowSystemInfo bool   `json:"showSystemInfo"`
	FullScreen     bool   `json:"fullScreen"`
	Background     string `json:"background"`
	GalleryPhotos  bool   `json:"galleryPhotos"`
}

var categories = map[string]bool{"games": true, "creative": true, "learning": true, "tools": true, "other": true}

// ValidStoreCategory is independent of the existing touchscreen presentation.
func ValidStoreCategory(category string) bool {
	return ValidCategory(category) || category == "music" || category == "information"
}

// ValidListingCategory is the wider set of store groups. The additional ones
// come only from the separate metadata file: older releases reject them in a
// manifest or in the catalog.
func ValidListingCategory(category string) bool {
	return ValidStoreCategory(category) || category == "streaming" || category == "audiobooks" || category == "entertainment" || category == "smart-home"
}

// listingCategories accepts one main and up to two further groups.
func listingCategories(values []string) []string {
	if len(values) < 1 || len(values) > 3 {
		return nil
	}
	for i, value := range values {
		if !ValidListingCategory(value) || slices.Contains(values[:i], value) {
			return nil
		}
	}
	return values
}

func ValidCategory(category string) bool     { return categories[category] }
func ValidBackground(background string) bool { return background == "system" || background == "app" }

func DefaultPresentation(a Manifest) Presentation {
	p := Presentation{Category: "games", ShowBackButton: true, ShowSystemInfo: true, Background: "system"}
	if ValidCategory(a.Category) {
		p.Category = a.Category
	}
	if a.Display.ShowBackButton != nil {
		p.ShowBackButton = *a.Display.ShowBackButton
	}
	if a.Display.ShowSystemInfo != nil {
		p.ShowSystemInfo = *a.Display.ShowSystemInfo
	}
	p.FullScreen = a.Display.FullScreen
	if ValidBackground(a.Display.Background) {
		p.Background = a.Display.Background
	}
	return p
}
func ValidPresentation(p Presentation, a Manifest) error {
	if !ValidCategory(p.Category) || !ValidBackground(p.Background) {
		return errors.New("invalid plugin category or background")
	}
	if p.GalleryPhotos && !hasPermission(a.Permissions, "photo-save") {
		return errors.New("photo-save permission is required for gallery publishing")
	}
	return nil
}
func hasPermission(list []string, permission string) bool {
	for _, s := range list {
		if s == permission {
			return true
		}
	}
	return false
}
func (m *Manager) presentationPath(id string) string {
	return filepath.Join(m.Root, "host-settings", id+".json")
}
func (m *Manager) presentation(a Manifest) Presentation {
	defaults := DefaultPresentation(a)
	file, err := os.ReadFile(m.presentationPath(a.ID))
	if err != nil {
		return defaults
	}
	var settings Presentation
	if json.Unmarshal(file, &settings) != nil || ValidPresentation(settings, a) != nil {
		return defaults
	}
	return settings
}

// HasSavedSettings lets the curated catalog choose a first-install menu
// category without overwriting a deliberate owner's per-app choice.
func (m *Manager) HasSavedSettings(id string) bool {
	if !CheckID(id) {
		return false
	}
	_, err := os.Lstat(m.presentationPath(id))
	return err == nil
}
func (m *Manager) Settings(id string) (Presentation, error) {
	a, err := m.Lookup(id)
	if err != nil {
		return Presentation{}, err
	}
	return a.Settings, nil
}
func (m *Manager) SetSettings(id string, p Presentation) (Presentation, error) {
	a, err := m.Lookup(id)
	if err != nil {
		return Presentation{}, err
	}
	if err = ValidPresentation(p, a.Manifest); err != nil {
		return Presentation{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := json.Marshal(p)
	if err != nil {
		return Presentation{}, err
	}
	if err = m.writeHostSetting(m.presentationPath(id), b); err != nil {
		return Presentation{}, err
	}
	return p, nil
}

// writeHostSetting replaces a host-owned settings file atomically. The caller
// holds m.mu.
func (m *Manager) writeHostSetting(target string, b []byte) error {
	dir := filepath.Join(m.Root, "host-settings")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// The settings directory is host-owned and outside app-controlled data.
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe host settings directory")
	}
	f, err := os.CreateTemp(dir, ".settings-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}

// GalleryDirectories returns only manifest-declared paths under the
// photo-save root. Arbitrary host paths and application files are forbidden.
func GalleryDirectories(a Manifest) []GalleryDirectory {
	if !hasPermission(a.Permissions, "photo-save") {
		return nil
	}
	if len(a.GalleryDirectories) > 0 {
		return a.GalleryDirectories
	}
	return []GalleryDirectory{{Path: "photos", Name: a.Name}}
}
func (m *Manager) GalleryPaths(id string) ([]GalleryDirectory, string, error) {
	a, err := m.Lookup(id)
	if err != nil {
		return nil, "", err
	}
	if !a.Enabled || !a.Settings.GalleryPhotos || !hasPermission(a.Permissions, "photo-save") {
		return nil, "", nil
	}
	root := filepath.Join(m.dataDir(), id)
	return GalleryDirectories(a.Manifest), root, nil
}

// GalleryRoot rejects symlinked parent segments, including the plugin's
// data directory. Consumers additionally check files on every read.
func (m *Manager) GalleryRoot(id, relative string) (string, bool) {
	if !CheckID(id) || !validGalleryDirectory(relative) {
		return "", false
	}
	base := m.dataDir()
	baseInfo, err := os.Lstat(base)
	if err != nil || !baseInfo.IsDir() || baseInfo.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	current := base
	for _, segment := range append([]string{id}, strings.Split(relative, "/")...) {
		current = filepath.Join(current, segment)
		st, err := os.Lstat(current)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
	}
	return current, true
}

// HasPhotoPermission exposes the permission check to the gallery host.
func HasPhotoPermission(permissions []string) bool { return hasPermission(permissions, "photo-save") }
