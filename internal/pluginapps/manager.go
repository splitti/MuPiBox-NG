// Package pluginapps manages independently built, web-only .mupiapp packages.
// The host never executes native binaries or trusts manifest capabilities.
package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	MaxArchiveBytes    int64  = 25 << 20
	MaxFiles                  = 200
	MaxFileBytes       uint64 = 20 << 20
	MaxTotalBytes      uint64 = 50 << 20
	MaxManifestBytes   uint64 = 1 << 20
	MaxAppStorageBytes int64  = 32 << 20
	MaxAppStorageKeys         = 512
)

var appID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$`)
var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
var allowedExtensions = map[string]bool{
	".html": true, ".htm": true, ".js": true, ".mjs": true, ".css": true, ".wasm": true,
	".json": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true,
	".svg": true, ".ico": true, ".woff": true, ".woff2": true, ".ttf": true,
	".mp3": true, ".ogg": true, ".wav": true, ".txt": true,
}

type Display struct {
	Orientation    string `json:"orientation,omitempty"`
	MinWidth       int    `json:"minWidth,omitempty"`
	MinHeight      int    `json:"minHeight,omitempty"`
	ShowBackButton *bool  `json:"showBackButton,omitempty"`
	ShowSystemInfo *bool  `json:"showSystemInfo,omitempty"`
	FullScreen     bool   `json:"fullScreen,omitempty"`
	Background     string `json:"background,omitempty"`
}

// GalleryDirectory names a photo album within the app's photo-save data
// directory. Never provide arbitrary filesystem paths to a plugin.
type GalleryDirectory struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

var galleryComponent = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// validSharedDirectory accepts only relative, non-hidden, simple directory
// components. It cannot express a filesystem path outside the app namespace.
func ValidSharedDirectory(directory string) bool {
	if directory == "" || len(directory) > 120 {
		return false
	}
	parts := strings.Split(directory, "/")
	if len(parts) > 6 {
		return false
	}
	for _, part := range parts {
		if part == "" || !galleryComponent.MatchString(part) {
			return false
		}
	}
	return true
}

func validGalleryDirectory(directory string) bool {
	if directory == "edited" {
		return true
	}
	if len(directory) == 0 || len(directory) > 160 {
		return false
	}
	parts := strings.Split(directory, "/")
	if len(parts) > 6 || parts[0] != "photos" {
		return false
	}
	for _, part := range parts {
		if len(part) == 0 || !galleryComponent.MatchString(part) {
			return false
		}
	}
	return true
}

type Manifest struct {
	APIVersion         string             `json:"apiVersion"`
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	Description        string             `json:"description,omitempty"`
	Author             string             `json:"author,omitempty"`
	Version            string             `json:"version"`
	Runtime            string             `json:"runtime"`
	Entry              string             `json:"entry"`
	Icon               string             `json:"icon,omitempty"`
	Cover              string             `json:"cover,omitempty"`
	Permissions        []string           `json:"permissions"`
	NetworkHosts       []string           `json:"networkHosts,omitempty"`
	Display            Display            `json:"display,omitempty"`
	Category           string             `json:"category,omitempty"`
	StoreCategory      string             `json:"storeCategory,omitempty"`
	GalleryDirectories []GalleryDirectory `json:"galleryDirectories,omitempty"`
	SharedDirectories  []string           `json:"sharedDirectories,omitempty"`
	AdminSettings      *AdminSettingsSpec `json:"adminSettings,omitempty"`
	Admin              *AdminSurface      `json:"admin,omitempty"`
	PermissionReasons  map[string]string  `json:"permissionReasons,omitempty"`
	StatusBar          *StatusBar         `json:"statusBar,omitempty"`
	Requires           *Requires          `json:"requires,omitempty"`
	Integrations       []Integration      `json:"integrations,omitempty"`
}
type App struct {
	Manifest
	Enabled  bool         `json:"enabled"`
	Settings Presentation `json:"settings"`
}
type Manager struct {
	Root string
	mu   sync.Mutex
}

func (m *Manager) appsDir() string { return filepath.Join(m.Root, "installed") }
func (m *Manager) dataDir() string { return filepath.Join(m.Root, "data") }
func CheckID(id string) bool       { return len(id) <= 100 && appID.MatchString(id) }
func validPath(s string) bool {
	if s == "" || len(s) > 240 || !utf8.ValidString(s) || strings.ContainsAny(s, "\\\\\x00:") || strings.HasPrefix(s, "/") || path.Clean(s) != s || !regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`).MatchString(s) {
		return false
	}
	for _, p := range strings.Split(s, "/") {
		if p == "." || p == ".." || p == "" || strings.HasPrefix(p, ".") {
			return false
		}
	}
	return allowedExtensions[strings.ToLower(path.Ext(s))]
}

// The same allowlist validates developer uploads and curated catalog entries.
// Never accept undeclared capabilities merely because an Admin approved them.
var allowedPermissions = map[string]bool{
	"storage": true, "controller": true, "audio": true, "camera": true, "photo-save": true, "photo-import": true,
	"shared-assets": true, "links": true, "homeassistant": true, "timers": true, "weather": true, "football": true, "wled": true, "audiobookshelf": true,
	"device-status": true, "playback": true, "playback-control": true, "media-library": true, "media-library-control": true, "optical-media": true, "cover-art": true, "coloring-pages": true,
}

const permissionNames = "storage, controller, audio, camera, photo-save, photo-import, shared-assets, links, homeassistant, timers, weather, football, device-status, playback, playback-control, media-library, media-library-control, optical-media, cover-art, coloring-pages, wled, audiobookshelf"

// ValidatePermissions runs before any package is unpacked, so an invalid
// manifest cannot create an installed directory or replace an existing app.
func ValidatePermissions(permissions []string) error {
	if len(permissions) > len(allowedPermissions) {
		return fmt.Errorf("manifest.json: too many permissions (allowed: %s)", permissionNames)
	}
	seen := make(map[string]bool, len(permissions))
	for _, permission := range permissions {
		if !allowedPermissions[permission] {
			hint := ""
			if permission == "photos" {
				hint = "; did you mean \"photo-save\"?"
			}
			return fmt.Errorf("manifest.json: unknown permission %q%s; allowed: %s", permission, hint, permissionNames)
		}
		if seen[permission] {
			return fmt.Errorf("manifest.json: duplicate permission %q", permission)
		}
		seen[permission] = true
	}
	return nil
}

func ValidateManifest(a Manifest, assets map[string]bool) error {
	return validateManifest(a, assets, false)
}

func validateManifest(a Manifest, assets map[string]bool, notes bool) error {
	if notes {
		if err := validateNotesManifest(a); err != nil {
			return err
		}
	}
	if a.APIVersion != "1" || (a.Runtime != "web" && a.Runtime != "qtquick-scene" && !notes) {
		return errors.New("unsupported plugin API/runtime; allowed: web, qtquick-scene API 1")
	}
	if !CheckID(a.ID) || !semver.MatchString(a.Version) || strings.TrimSpace(a.Name) == "" || len(a.Name) > 100 || len(a.Description) > 1000 || len(a.Author) > 120 {
		return errors.New("invalid plugin manifest metadata")
	}
	if (!validPath(a.Entry) && !(notes && validNotesQML(a.Entry))) || !assets[a.Entry] {
		return errors.New("missing/invalid plugin entry")
	}
	if a.Runtime == "web" && !strings.EqualFold(path.Ext(a.Entry), ".html") {
		return errors.New("web entry must be HTML")
	}
	if a.Runtime == "qtquick-scene" {
		if !strings.EqualFold(path.Ext(a.Entry), ".json") || strings.HasPrefix(a.Entry, "admin/") ||
			len(a.SharedDirectories) != 0 || len(a.GalleryDirectories) != 0 {
			return errors.New("qtquick-scene requires a JSON entry without capabilities (preview runtime)")
		}
	}
	if a.Icon != "" && (!validPath(a.Icon) || !assets[a.Icon]) {
		return errors.New("missing/invalid icon")
	}
	// Native Qt cover artwork must use a raster format. SVG is valid as a
	// browser app icon but is not reliably supported by Qt Quick on DietPi.
	if a.Cover != "" {
		extension := strings.ToLower(path.Ext(a.Cover))
		if !validPath(a.Cover) || !assets[a.Cover] ||
			(extension != ".png" && extension != ".jpg" && extension != ".jpeg" && extension != ".webp") {
			return errors.New("cover must name an existing PNG/JPEG/WebP asset")
		}
	}
	if a.Runtime == "qtquick-scene" {
		// Native scenes are data-only. Their trusted host implementation can
		// access exactly these three existing scoped SDK capabilities.
		for _, permission := range a.Permissions {
			if permission != "audio" && permission != "storage" && permission != "controller" {
				return errors.New("qtquick-scene supports only audio, storage and controller permissions")
			}
		}
	}
	if len(a.NetworkHosts) != 0 {
		return errors.New("network permissions are not supported in host v1")
	}
	if err := ValidatePermissions(a.Permissions); err != nil {
		return err
	}
	if err := ValidateAdminSettingsSpec(a.AdminSettings); err != nil {
		return err
	}
	if err := ValidatePermissionReasons(a.PermissionReasons, requestedAppGrants(App{Manifest: a})); err != nil {
		return err
	}
	if err := ValidateAdminSurface(a.Admin, a, assets); err != nil {
		return err
	}
	if a.Display.MinWidth < 0 || a.Display.MinWidth > 8192 || a.Display.MinHeight < 0 || a.Display.MinHeight > 8192 {
		return errors.New("invalid display dimensions")
	}
	if a.Display.Orientation != "" && a.Display.Orientation != "landscape" && a.Display.Orientation != "portrait" && a.Display.Orientation != "any" {
		return errors.New("invalid display orientation")
	}
	if a.StoreCategory != "" && !ValidStoreCategory(a.StoreCategory) || a.Category != "" && !ValidCategory(a.Category) || a.Display.Background != "" && !ValidBackground(a.Display.Background) {
		return errors.New("invalid plugin category/background")
	}
	if err := validateStatusBar(a); err != nil {
		return err
	}
	if err := validateIntegrations(a); err != nil {
		return err
	}
	if len(a.GalleryDirectories) > 8 {
		return errors.New("too many gallery directories")
	}
	if len(a.GalleryDirectories) > 0 && !hasPermission(a.Permissions, "photo-save") {
		return errors.New("gallery directories require photo-save permission")
	}
	// Shared SMB content requires a separate owner-approved permission.
	// Empty declarations in older installed manifests remain loadable, but
	// the host grants no open-ended access to undeclared directories.
	if len(a.SharedDirectories) > 8 {
		return errors.New("too many shared directories")
	}
	if len(a.SharedDirectories) > 0 && !hasPermission(a.Permissions, "shared-assets") {
		return errors.New("shared directories require shared-assets permission")
	}
	for i, directory := range a.SharedDirectories {
		if !ValidSharedDirectory(directory) {
			return errors.New("invalid shared directory")
		}
		for _, previous := range a.SharedDirectories[:i] {
			if strings.EqualFold(directory, previous) ||
				strings.HasPrefix(strings.ToLower(directory), strings.ToLower(previous)+"/") ||
				strings.HasPrefix(strings.ToLower(previous), strings.ToLower(directory)+"/") {
				return errors.New("duplicate or overlapping shared directories")
			}
		}
	}
	seenGallery := map[string]bool{}
	for _, directory := range a.GalleryDirectories {
		if !validGalleryDirectory(directory.Path) || len(directory.Name) > 100 || seenGallery[directory.Path] {
			return errors.New("invalid or duplicate gallery directory")
		}
		seenGallery[directory.Path] = true
	}
	return nil
}

type scanned struct {
	manifest Manifest
	files    []*zip.File
	content  map[string]bool
}

func scanArchive(blob []byte) (scanned, error) {
	return scanArchiveForRuntime(blob, false)
}
func scanArchiveForRuntime(blob []byte, notes bool) (scanned, error) {
	var result scanned
	if len(blob) == 0 || int64(len(blob)) > MaxArchiveBytes {
		return result, errors.New("archive is empty or exceeds 25 MiB")
	}
	zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return result, err
	}
	var total uint64
	lower := map[string]bool{}
	result.content = map[string]bool{}
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") {
			return scanned{}, fmt.Errorf("directory entries are not permitted: %q", name)
		}
		if (!validPath(name) && !(notes && validNotesQML(name))) || f.Mode()&fs.ModeType != 0 {
			return scanned{}, fmt.Errorf("unsafe path or file type: %q", name)
		}
		if lower[strings.ToLower(name)] {
			return scanned{}, fmt.Errorf("duplicate filename: %q", name)
		}
		lower[strings.ToLower(name)] = true
		if f.UncompressedSize64 > MaxFileBytes || total+f.UncompressedSize64 > MaxTotalBytes {
			return scanned{}, errors.New("archive exceeds expanded size limit")
		}
		if f.UncompressedSize64 > 1<<20 && f.UncompressedSize64 > uint64(f.CompressedSize64)*250 {
			return scanned{}, errors.New("archive exceeds compression ratio limit")
		}
		if f.Flags&1 != 0 {
			return scanned{}, errors.New("encrypted files are not permitted")
		}
		total += f.UncompressedSize64
		if f.FileInfo().IsDir() {
			return scanned{}, errors.New("directories not permitted")
		}
		result.files = append(result.files, f)
		result.content[name] = true
		if len(result.files) > MaxFiles {
			return scanned{}, errors.New("too many archive files")
		}
	}
	if !result.content["manifest.json"] {
		return scanned{}, errors.New("manifest.json missing")
	}
	for _, f := range result.files {
		if f.Name != "manifest.json" {
			continue
		}
		if f.UncompressedSize64 > MaxManifestBytes {
			return scanned{}, errors.New("manifest too large")
		}
		rc, err := f.Open()
		if err != nil {
			return scanned{}, err
		}
		body, err := io.ReadAll(io.LimitReader(rc, int64(MaxManifestBytes)+1))
		rc.Close()
		if err != nil {
			return scanned{}, err
		}
		if err := json.Unmarshal(body, &result.manifest); err != nil {
			return scanned{}, fmt.Errorf("invalid manifest: %w", err)
		}
		break
	}
	if err := validateManifest(result.manifest, result.content, notes); err != nil {
		return scanned{}, err
	}
	if result.manifest.ID == "community.mupi-run-native" && result.manifest.Runtime != "qtquick-scene" {
		return scanned{}, errors.New("runner preview ID requires the built-in scene engine")
	}
	if result.manifest.Runtime == "qtquick-scene" {
		// Native scene assets remain data-only. Optional browser management
		// assets live in a separate admin subtree and never enter the scene.
		for _, f := range result.files {
			switch strings.ToLower(path.Ext(f.Name)) {
			case ".html", ".htm", ".js", ".mjs", ".svg":
				if result.manifest.Admin != nil && strings.HasPrefix(f.Name, "admin/") {
					continue
				}
				fallthrough
			case ".wasm":
				return scanned{}, fmt.Errorf("executable or active asset is forbidden in qtquick-scene: %q", f.Name)
			}
		}
		for _, f := range result.files {
			if f.Name != result.manifest.Entry {
				continue
			}
			if f.UncompressedSize64 > MaxQtSceneBytes {
				return scanned{}, errors.New("qtquick scene too large")
			}
			rc, err := f.Open()
			if err != nil {
				return scanned{}, err
			}
			data, err := io.ReadAll(io.LimitReader(rc, MaxQtSceneBytes+1))
			rc.Close()
			if err != nil {
				return scanned{}, err
			}
			sceneAssets := make(map[string]bool, len(result.content))
			for name := range result.content {
				if !strings.HasPrefix(name, "admin/") {
					sceneAssets[name] = true
				}
			}
			if err := ValidateQtScene(data, sceneAssets, result.manifest.Permissions); err != nil {
				return scanned{}, err
			}
			var selector struct{ Engine string }
			if err := json.Unmarshal(data, &selector); err != nil {
				return scanned{}, err
			}
			if (selector.Engine == "mupi-run-v1") != (result.manifest.ID == "community.mupi-run-native") {
				return scanned{}, errors.New("runner preview ID and engine must match")
			}
			if selector.Engine == "mupi-run-v1" {
				// The optional versioned HUD is data-only; validate it before
				// committing the installation. Older packages remain valid.
				if result.content[RunnerHUDAsset] {
					for _, member := range result.files {
						if member.Name != RunnerHUDAsset {
							continue
						}
						if member.UncompressedSize64 > MaxRunnerHUDBytes {
							return scanned{}, errors.New("runner HUD exceeds 4 KiB")
						}
						r, err := member.Open()
						if err != nil {
							return scanned{}, err
						}
						data, readErr := io.ReadAll(io.LimitReader(r, MaxRunnerHUDBytes+1))
						r.Close()
						if readErr != nil {
							return scanned{}, readErr
						}
						if err := ValidateRunnerHUD(data); err != nil {
							return scanned{}, err
						}
						break
					}
				}
				for _, member := range result.files {
					size, ok := runnerArt[member.Name]
					if !ok {
						continue
					}
					r, err := member.Open()
					if err != nil {
						return scanned{}, err
					}
					config, err := png.DecodeConfig(io.LimitReader(r, 128<<10))
					r.Close()
					if err != nil || config.Width != size[0] || config.Height != size[1] {
						return scanned{}, fmt.Errorf("invalid runner image: %s", member.Name)
					}
				}
			}
			break
		}
	}
	return result, nil
}
func Inspect(blob []byte) (Manifest, error) { s, err := scanArchive(blob); return s.manifest, err }

// InstallOptions carries what only the box knows about an installation.
type InstallOptions struct {
	// StartDisabled is asked for a new app; updates keep their state.
	StartDisabled func(Manifest) bool
}

func (m *Manager) Install(blob []byte, approved []string, options ...InstallOptions) (App, error) {
	s, err := scanArchive(blob)
	if err != nil {
		return App{}, err
	}
	if s.manifest.ID == NotesID {
		return App{}, errors.New("Lost Notes installs through the signed Qt catalog")
	}
	return m.install(s, approved, false, options...)
}

func (m *Manager) install(s scanned, approved []string, updateOnly bool, options ...InstallOptions) (App, error) {
	var empty App
	if err := ValidatePermissions(approved); err != nil {
		return empty, fmt.Errorf("invalid permission approval: %w", err)
	}
	if !SamePermissions(approved, s.manifest.Permissions) {
		return empty, errors.New("manifest permissions not explicitly approved")
	}
	// <id>.previous is the name of a replaced version.
	if strings.HasSuffix(s.manifest.ID, previousSuffix) {
		return empty, errors.New("reserved app ID")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.recoverLocked(s.manifest.ID); err != nil {
		return empty, err
	}
	// Check under the same lock as Remove and the package replacement.
	if updateOnly {
		current, err := m.Lookup(s.manifest.ID)
		if err != nil || CompareVersions(current.Version, s.manifest.Version) >= 0 {
			return empty, errors.New("app no longer installed or update no longer newer")
		}
	}
	if err := os.MkdirAll(m.appsDir(), 0700); err != nil {
		return empty, err
	}
	staged, err := os.MkdirTemp(m.appsDir(), stagedPrefix)
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(staged)
	root, err := os.OpenRoot(staged)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	dirMode, fileMode := fs.FileMode(0700), fs.FileMode(0600)
	if s.manifest.Runtime == NotesRuntime {
		// Its mounted /app tree must be readable by the DynamicUser guest.
		// The Manager's installed parent remains private (0700).
		dirMode, fileMode = 0755, 0644
		if err := os.Chmod(staged, dirMode); err != nil {
			return empty, err
		}
		if err := os.WriteFile(filepath.Join(staged, notesInstalledMarker), nil, 0600); err != nil {
			return empty, err
		}
	}
	for _, f := range s.files {
		destination, err := filepath.Localize(f.Name)
		if err != nil {
			return empty, err
		}
		if err := root.MkdirAll(filepath.Dir(destination), dirMode); err != nil {
			return empty, err
		}
		out, err := root.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
		if err != nil {
			return empty, err
		}
		if s.manifest.Runtime == NotesRuntime {
			// The backend runs with UMask=0077.
			if err := out.Chmod(fileMode); err != nil {
				out.Close()
				return empty, err
			}
			for dir := filepath.Dir(destination); dir != "."; dir = filepath.Dir(dir) {
				if err := root.Chmod(dir, dirMode); err != nil {
					out.Close()
					return empty, err
				}
			}
		}
		rc, err := f.Open()
		if err != nil {
			out.Close()
			return empty, err
		}
		n, err := io.Copy(out, io.LimitReader(rc, int64(MaxFileBytes)+1))
		rc.Close()
		closeErr := out.Close()
		if err != nil {
			return empty, err
		}
		if closeErr != nil {
			return empty, closeErr
		}
		if n != int64(f.UncompressedSize64) {
			return empty, errors.New("zip file length mismatch")
		}
	}
	target := filepath.Join(m.appsDir(), s.manifest.ID)
	// Updates must not silently re-enable an app that a parent disabled.
	if _, err := os.Stat(filepath.Join(target, ".disabled")); err == nil {
		if err := os.WriteFile(filepath.Join(staged, ".disabled"), []byte("disabled"), 0600); err != nil {
			return empty, err
		}
	}
	if _, err := os.Stat(target); os.IsNotExist(err) {
		for _, o := range options {
			if o.StartDisabled != nil && o.StartDisabled(s.manifest) {
				if err := os.WriteFile(filepath.Join(staged, ".disabled"), []byte("disabled"), 0600); err != nil {
					return empty, err
				}
			}
		}
	}
	if err := syncTree(staged); err != nil {
		return empty, err
	}
	old := target + previousSuffix
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			return empty, err
		}
	} else if !os.IsNotExist(err) {
		return empty, err
	} else if err := m.clearAutostartLocked(s.manifest.ID); err != nil {
		return empty, err
	}
	if err := os.Rename(staged, target); err != nil {
		if _, e := os.Stat(old); e == nil {
			_ = os.Rename(old, target)
		}
		return empty, err
	}
	// The old version goes only once the new one is safely in place.
	if err := syncDir(m.appsDir()); err != nil {
		log.Printf("CommunityApps: keeping the previous version of %s until the next start: %v", s.manifest.ID, err)
	} else {
		_ = os.RemoveAll(old)
	}
	_, disabledErr := os.Stat(filepath.Join(target, ".disabled"))
	return App{Manifest: s.manifest, Enabled: os.IsNotExist(disabledErr), Settings: m.presentation(s.manifest)}, nil
}
func (m *Manager) List() ([]App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(m.appsDir())
	if os.IsNotExist(err) {
		return []App{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []App{}
	for _, entry := range entries {
		if !entry.IsDir() || !CheckID(entry.Name()) {
			continue
		}
		app, err := m.Lookup(entry.Name())
		if err == nil {
			result = append(result, app)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}
func (m *Manager) Lookup(id string) (App, error) {
	if !CheckID(id) {
		return App{}, os.ErrNotExist
	}
	raw, err := os.ReadFile(filepath.Join(m.appsDir(), id, "manifest.json"))
	if err != nil {
		return App{}, err
	}
	var a Manifest
	if err := json.Unmarshal(raw, &a); err != nil {
		return App{}, err
	}
	if a.ID != id || a.APIVersion != "1" || !supportedInstalledRuntime(a) {
		return App{}, os.ErrNotExist
	}
	if a.Runtime == NotesRuntime {
		marker, err := os.Lstat(filepath.Join(m.appsDir(), id, notesInstalledMarker))
		if err != nil || !marker.Mode().IsRegular() {
			return App{}, os.ErrNotExist
		}
	}
	_, disabledErr := os.Stat(filepath.Join(m.appsDir(), id, ".disabled"))
	if disabledErr != nil && !os.IsNotExist(disabledErr) {
		return App{}, disabledErr
	}
	return App{Manifest: a, Enabled: os.IsNotExist(disabledErr), Settings: m.presentation(a)}, nil
}
func (m *Manager) File(id, asset string) (string, error) {
	if !CheckID(id) || !validPath(asset) {
		return "", os.ErrNotExist
	}
	app, err := m.Lookup(id)
	if err != nil {
		return "", err
	}
	if !app.Enabled {
		return "", os.ErrPermission
	}
	return m.regularFile(id, asset)
}

// CoverFile finds the declared cover of an app, whether it is enabled or not.
func (m *Manager) CoverFile(id string) (string, error) {
	if !CheckID(id) {
		return "", os.ErrNotExist
	}
	app, err := m.Lookup(id)
	if err != nil {
		return "", err
	}
	if app.Cover == "" || !validPath(app.Cover) {
		return "", os.ErrNotExist
	}
	return m.regularFile(id, app.Cover)
}

func (m *Manager) regularFile(id, asset string) (string, error) {
	full := filepath.Join(m.appsDir(), id, filepath.FromSlash(asset))
	fi, err := os.Lstat(full)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", os.ErrNotExist
	}
	return full, nil
}

// SetEnabled allows the administrator to hide or block individual apps,
// independently of the global Games service and parental-provider rules.
func (m *Manager) SetEnabled(id string, enabled bool) error {
	if !CheckID(id) {
		return os.ErrNotExist
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	app, err := m.Lookup(id)
	if err != nil {
		return err
	}
	marker := filepath.Join(m.appsDir(), id, ".disabled")
	if enabled {
		if !app.Enabled {
			if err := m.clearAutostartLocked(id); err != nil {
				return err
			}
		}
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.WriteFile(marker, []byte("disabled"), 0600); err != nil {
		return err
	}
	// A failure to clear the selection must never prevent token revocation.
	if err := m.clearAutostartLocked(id); err != nil {
		log.Printf("CommunityApps: could not clear disabled autostart selection: %v", err)
	}
	return nil
}
func (m *Manager) Remove(id string) error {
	if !CheckID(id) {
		return os.ErrNotExist
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.Lookup(id); err != nil {
		return err
	}
	// A leftover old version would otherwise come back at the next start.
	if err := os.RemoveAll(filepath.Join(m.appsDir(), id+previousSuffix)); err != nil {
		return err
	}
	// Renamed first, so that a power cut cannot leave half an app behind.
	trash, err := os.MkdirTemp(m.appsDir(), removedPrefix)
	if err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(m.appsDir(), id), filepath.Join(trash, id)); err != nil {
		_ = os.Remove(trash)
		return err
	}
	if err := os.RemoveAll(trash); err != nil {
		log.Printf("CommunityApps: files of %s are deleted at the next start: %v", id, err)
	}
	if err := os.Remove(m.statusBarGrantPath(id)); err != nil && !os.IsNotExist(err) {
		log.Printf("CommunityApps: could not withdraw the status bar approval: %v", err)
	}
	if err := m.clearAutostartLocked(id); err != nil {
		log.Printf("CommunityApps: could not clear removed autostart selection: %v", err)
	}
	return nil
}
func (m *Manager) StorageGet(id, key string) (json.RawMessage, error) {
	if _, err := m.Lookup(id); err != nil {
		return nil, err
	}
	if !validKey(key) {
		return nil, errors.New("invalid storage key")
	}
	blob, err := os.ReadFile(filepath.Join(m.dataDir(), id, key+".json"))
	if os.IsNotExist(err) {
		return json.RawMessage("null"), nil
	}
	return blob, err
}
func validKey(key string) bool {
	return len(key) > 0 && len(key) <= 80 && regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`).MatchString(key) && key != "." && key != ".."
}
func (m *Manager) StorageSet(id, key string, value json.RawMessage) error {
	if _, err := m.Lookup(id); err != nil {
		return err
	}
	if !validKey(key) || len(value) > 65536 || !json.Valid(value) {
		return errors.New("invalid storage value")
	}
	dest := filepath.Join(m.dataDir(), id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(dest, 0700); err != nil {
		return err
	}
	// Explicit per-app quota: no plugin can fill the OS partition with
	// thousands of 64-KiB storage.set calls.
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	var currentBytes int64
	jsonKeys := 0
	existing := false
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || !e.Type().IsRegular() {
			continue
		}
		jsonKeys++ // Image subdirectories must not consume JSON key slots.
		info, err := e.Info()
		if err != nil {
			return err
		}
		if e.Name() == key+".json" {
			existing = true
		} else {
			currentBytes += info.Size()
		}
	}
	if (!existing && jsonKeys >= MaxAppStorageKeys) || currentBytes+int64(len(value)) > MaxAppStorageBytes {
		return errors.New("app storage quota exceeded (512 keys / 32 MiB)")
	}
	tmp, err := os.CreateTemp(dest, ".storage-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(value); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dest, key+".json"))
}
