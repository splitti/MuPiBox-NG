package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"

	"mupibox/internal/connectivity"
)

// gallery is a read-only, strictly directory-scoped image viewer. The
// administrator places albums as subfolders inside music/Fotos, or inside
// the configured Fotos folder on a mounted NAS share. No caller-supplied
// absolute paths or arbitrary filesystem browsing are accepted.
//
// The album list carries only counts and covers; photos are fetched page by
// page (photos_url), so a large Fotos tree no longer turns into one
// multi-megabyte response for the touch UI.
const (
	galleryMaxAlbumsPerSource = 150
	galleryMaxPhotosPerAlbum  = 5000
	galleryMaxPhotoBytes      = 100 << 20
	galleryDefaultPageSize    = 120
	galleryCacheTTL           = time.Minute
	// The fallback album searches the local Fotos folder recursively and
	// stands in when a NAS share or Immich is unavailable.
	galleryFallbackSource    = "fallback"
	galleryFallbackAlbumKey  = "fotos"
	galleryFallbackMaxDepth  = 8
	galleryFallbackMaxDirs   = 2000
	galleryFallbackMaxPhotos = 3000
)

// gallerySourceTimeout bounds how long the album list waits for NAS shares
// and Immich. A NAS that went to sleep can block directory reads for a long
// time even on a soft mount; whatever does not answer in time counts as
// unavailable. A variable only so tests can shorten it.
var gallerySourceTimeout = 5 * time.Second

type galleryPhoto struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	// Video marks a clip at URL; Poster is its still, if the source has one.
	Video  bool   `json:"video,omitempty"`
	Poster string `json:"poster,omitempty"`
}
type galleryAlbum struct {
	ID         string `json:"id,omitempty"`
	Paged      bool   `json:"paged,omitempty"`
	PhotosURL  string `json:"photos_url,omitempty"`
	Fallback   bool   `json:"fallback,omitempty"`
	Source     string `json:"source"`
	SourceName string `json:"source_name"`
	Name       string `json:"name"`
	Count      int    `json:"count"`
	Cover      string `json:"cover"`
	// Photos stays empty in album lists (kept for older touch UIs); the
	// pages behind PhotosURL deliver them.
	Photos []galleryPhoto `json:"photos"`
}
type gallerySource struct {
	ID, Name, Root string
	// A chosen NAS directory is an album itself, not a parent of albums.
	Direct    bool
	AlbumKey  string
	AlbumName string
	// Videos lists clips too.
	Videos bool
}

type galleryFallbackPhoto struct {
	dir  string // relative to the Fotos folder, slash separated, "" = top
	name string
}

type galleryListing struct {
	names []string
	at    time.Time
}

// Photo relative paths never come from an HTTP client. They are discovered
// with a bounded, symlink-free walk inside a configured gallery album.
type galleryNestedPhoto struct {
	subdir string
	name   string
}

// Do not follow links or mount escape paths. .nomedia hides its subtree.
// A bounded scan prevents an enormous NAS tree from stalling the UI.
func galleryNestedPhotos(root string, videos bool) []galleryNestedPhoto {
	out := make([]galleryNestedPhoto, 0)
	visited := 0
	var walk func(string, string, int)
	walk = func(dir, rel string, depth int) {
		if depth > galleryFallbackMaxDepth || visited >= galleryFallbackMaxDirs || len(out) >= galleryMaxPhotosPerAlbum || !galleryDir(dir) {
			return
		}
		visited++
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if library.IsNoMediaMarker(entry.Name()) {
				return
			}
		}
		sort.Slice(entries, func(i, j int) bool { return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name()) })
		for _, entry := range entries {
			if len(out) >= galleryMaxPhotosPerAlbum {
				return
			}
			name := entry.Name()
			if !gallerySafeName(name) || library.IsStorageSystemDirectory(name) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if entry.Type().IsRegular() && galleryShows(name, videos) {
				out = append(out, galleryNestedPhoto{subdir: rel, name: name})
			}
		}
		for _, entry := range entries {
			if len(out) >= galleryMaxPhotosPerAlbum || visited >= galleryFallbackMaxDirs {
				return
			}
			name := entry.Name()
			if !gallerySafeName(name) || library.IsStorageSystemDirectory(name) || !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			next := name
			if rel != "" {
				next = rel + "/" + name
			}
			walk(filepath.Join(dir, name), next, depth+1)
		}
	}
	walk(root, "", 0)
	return out
}

func gallerySafeSubdir(root, subdir string) (string, bool) {
	if subdir == "" {
		return root, galleryDir(root)
	}
	if len(subdir) > 512 {
		return "", false
	}
	current := root
	components := strings.Split(subdir, "/")
	if len(components) > galleryFallbackMaxDepth {
		return "", false
	}
	for _, component := range components {
		if !gallerySafeName(component) || library.IsStorageSystemDirectory(component) {
			return "", false
		}
		current = filepath.Join(current, component)
		if !galleryDir(current) {
			return "", false
		}
		if _, err := os.Lstat(filepath.Join(current, ".nomedia")); err == nil {
			return "", false
		}
	}
	return current, true
}

func galleryNestedURL(sourceID, album, root string, photo galleryNestedPhoto) (string, bool) {
	dir := root
	if photo.subdir != "" {
		var ok bool
		dir, ok = gallerySafeSubdir(root, photo.subdir)
		if !ok {
			return "", false
		}
	}
	imageURL, ok := galleryImageURL(sourceID, album, dir, photo.name)
	if !ok {
		return "", false
	}
	if photo.subdir != "" {
		imageURL += "&subdir=" + url.QueryEscape(photo.subdir)
	}
	return imageURL, true
}

// galleryRuntime caches what every photo request would otherwise recompute:
// settings, NAS mount checks and folder resolution over SMB per image.
type galleryRuntime struct {
	mu            sync.Mutex
	refreshMu     sync.Mutex // one source re-resolution at a time
	sources       []gallerySource
	sourcesFolder string
	sourcesAt     time.Time
	listings      map[string]galleryListing
	fallbackRoot  string
	fallback      []galleryFallbackPhoto
	fallbackAt    time.Time
	nasClaims     map[string]map[uint64]time.Time // running resolutions per share
	nasClaimSeq   uint64
	immich        immichRuntime
	video         galleryVideoRuntime
	photoprism    photoprismRuntime
	nextcloud     nextcloudRuntime
	synology      synologyRuntime
	icloud        icloudRuntime
}

func gallerySelectedKey(relative string) string {
	return "p" + base64.RawURLEncoding.EncodeToString([]byte(relative))
}

func galleryDecodeKey(key string) (string, bool) {
	if !strings.HasPrefix(key, "p") {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(key[1:])
	return string(raw), err == nil
}

func (a *API) gallerySettings() (bool, string) {
	if a == nil || a.Store == nil {
		return false, ""
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !settings.Services.Gallery.Enabled {
		return false, ""
	}
	return true, settings.Services.Gallery.NASFolder
}
func (a *API) galleryLocalDir() string {
	if a != nil {
		if dir := strings.TrimSpace(a.GalleryDir); dir != "" {
			return filepath.Clean(dir)
		}
		if dir := strings.TrimSpace(a.MusicDir); dir != "" {
			return filepath.Join(dir, "Fotos")
		}
	}
	return "/srv/mupibox/music/Fotos"
}

// The administrator may choose photo folders anywhere INSIDE the local
// music share, but never from arbitrary system paths. Existing installations
// keep using MusicDir/Fotos until they explicitly save a selection.
func (a *API) galleryLocalMusicRoot() string {
	if a != nil && strings.TrimSpace(a.MusicDir) != "" {
		return filepath.Clean(a.MusicDir)
	}
	return filepath.Dir(a.galleryLocalDir())
}

// galleryLocalSelectedPath rejects symlinks in every descendant segment.
// EvalSymlinks alone would allow symbolic links inside the media share and
// make carefully scoped child selections harder to reason about.
func (a *API) galleryLocalSelectedPath(relative string) (string, error) {
	if err := store.ValidateGalleryLocalFolders([]string{relative}); err != nil {
		return "", err
	}
	root := a.galleryLocalMusicRoot()
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if !galleryDir(realRoot) {
		return "", fmt.Errorf("local media root is unavailable")
	}
	current := realRoot
	if relative == "" {
		return current, nil
	}
	for _, part := range strings.Split(relative, "/") {
		current = filepath.Join(current, part)
		if !galleryDir(current) {
			return "", fmt.Errorf("local photo directory is unavailable or contains a symlink")
		}
	}
	return current, nil
}

type galleryFolderEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (a *API) galleryBrowseLocal(relative string) ([]galleryFolderEntry, error) {
	_, err := a.galleryLocalSelectedPath(relative)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(a.galleryLocalMusicRoot())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := relative
	if name == "" {
		name = "."
	}
	folder, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	entries, err := folder.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	result := make([]galleryFolderEntry, 0)
	for _, item := range entries {
		if len(result) >= 300 {
			break
		}
		if !item.IsDir() || item.Type()&os.ModeSymlink != 0 || !gallerySafeName(item.Name()) {
			continue
		}
		child := item.Name()
		if relative != "" {
			child = relative + "/" + child
		}
		if info, err := root.Lstat(child); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		result = append(result, galleryFolderEntry{Name: item.Name(), Path: child})
	}
	sort.SliceStable(result, func(i, j int) bool { return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name) })
	return result, nil
}

func (a *API) registerGalleryLocalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/gallery/local-folders", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		path := r.URL.Query().Get("path")
		directories, err := a.galleryBrowseLocal(path)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		config, err := a.Store.LoadGalleryLocalFolders()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if config.Paths == nil {
			config.Paths = []string{}
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"directories": directories, "path": path, "configured": config.Configured,
			"paths": config.Paths, "root": a.galleryLocalMusicRoot(),
		})
	})
	mux.HandleFunc("PUT /api/admin/gallery/local-folders", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var req struct {
			Paths []string `json:"paths"`
		}
		if err := decode(w, r, &req); err != nil {
			problem(w, 400, err)
			return
		}
		if err := store.ValidateGalleryLocalFolders(req.Paths); err != nil {
			problem(w, 400, err)
			return
		}
		// All selections must exist and be real directories inside the
		// local music share. Failed requests leave the previous state intact.
		for _, folder := range req.Paths {
			if _, err := a.galleryLocalSelectedPath(folder); err != nil {
				problem(w, 400, fmt.Errorf("invalid or unavailable photo folder %q: %w", folder, err))
				return
			}
		}
		saved, err := a.Store.SaveGalleryLocalFolders(req.Paths)
		if err != nil {
			problem(w, 500, err)
			return
		}
		a.galleryForgetSources()
		jsonResponse(w, http.StatusOK, saved)
	})
}

func gallerySupported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif":
		return true
	}
	return false
}
func gallerySafeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, "/\\\x00") && strings.TrimSpace(name) == name
}
func galleryDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
func galleryFile(path string) (os.FileInfo, bool) {
	info, err := os.Lstat(path)
	return info, err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}

// galleryText picks the box language's entry, English otherwise.
func (a *API) galleryText(texts map[string]string) string {
	if text := texts[strings.ToLower(strings.TrimSpace(a.boxLanguage()))]; text != "" {
		return text
	}
	return texts["en"]
}

var (
	galleryLocalNames = map[string]string{"de": "Lokal", "en": "Local", "es": "Local", "fr": "Local",
		"it": "Locale", "nl": "Lokaal", "sv": "Lokalt"}
	galleryFallbackNames = map[string]string{"de": "Fotos auf der Box", "en": "Photos on the box",
		"es": "Fotos en la caja", "fr": "Photos sur la box", "it": "Foto sul box",
		"nl": "Foto's op de box", "sv": "Foton på boxen"}
)

// galleryLocalSources also reports whether the administrator made an
// explicit local folder selection (which may be empty on purpose).
func (a *API) galleryLocalSources() ([]gallerySource, bool) {
	local := a.galleryText(galleryLocalNames)
	selection, err := a.Store.LoadGalleryLocalFolders()
	if err != nil || !selection.Configured {
		return []gallerySource{{ID: "local", Name: local, Root: a.galleryLocalDir()}}, false
	}
	list := []gallerySource{}
	for _, relative := range selection.Paths {
		dir, err := a.galleryLocalSelectedPath(relative)
		if err != nil {
			continue
		}
		name := filepath.Base(filepath.FromSlash(relative))
		if relative == "" {
			name = local
		}
		list = append(list, gallerySource{ID: "local", Name: local, Root: dir,
			Direct: true, AlbumKey: gallerySelectedKey(relative), AlbumName: name})
	}
	return list, true
}

func galleryNASName(mount store.NASMount) string {
	if name := strings.TrimSpace(mount.Name); name != "" {
		return name
	}
	return mount.ID
}

// galleryNASSources resolves one mounted share's photo folders. It touches
// the share (symlink resolution), so callers bound it with a timeout.
func galleryNASSources(mount store.NASMount, nasFolder string) []gallerySource {
	name := galleryNASName(mount)
	list := []gallerySource{}
	if mount.GalleryPathsConfigured {
		for _, relative := range mount.GalleryPaths {
			folder, err := nasPathWithinMount(mount.ID, relative)
			if err != nil || !galleryDir(folder) {
				continue
			}
			albumName := filepath.Base(filepath.FromSlash(relative))
			if relative == "" {
				albumName = name
			}
			list = append(list, gallerySource{
				ID: "nas-" + mount.ID, Name: name, Root: folder,
				Direct: true, AlbumKey: gallerySelectedKey(relative), AlbumName: albumName,
			})
		}
		return list
	}
	// Existing installations keep their legacy Fotos subfolder until
	// the administrator explicitly makes a gallery-folder selection.
	if folder, err := nasPathWithinMount(mount.ID, nasFolder); err == nil {
		list = append(list, gallerySource{ID: "nas-" + mount.ID, Name: name, Root: folder})
	}
	return list
}

type galleryNASResult struct {
	albums      []galleryAlbum
	sources     []gallerySource
	warning     string
	unavailable bool
}

// galleryClaimNAS limits work on a share that stopped answering: while one
// resolution of it has been blocked for longer than gallerySourceTimeout,
// further requests do not start new ones (which would pile up behind it).
func (a *API) galleryClaimNAS(id string) (uint64, bool) {
	a.gallery.mu.Lock()
	defer a.gallery.mu.Unlock()
	for _, started := range a.gallery.nasClaims[id] {
		if time.Since(started) > gallerySourceTimeout {
			return 0, false
		}
	}
	if a.gallery.nasClaims == nil {
		a.gallery.nasClaims = map[string]map[uint64]time.Time{}
	}
	if a.gallery.nasClaims[id] == nil {
		a.gallery.nasClaims[id] = map[uint64]time.Time{}
	}
	a.gallery.nasClaimSeq++
	a.gallery.nasClaims[id][a.gallery.nasClaimSeq] = time.Now()
	return a.gallery.nasClaimSeq, true
}

func (a *API) galleryReleaseNAS(id string, token uint64) {
	a.gallery.mu.Lock()
	delete(a.gallery.nasClaims[id], token)
	a.gallery.mu.Unlock()
}

// galleryStartNAS resolves (and with scan also lists) every enabled share in
// the background and returns a function that collects the results until ctx
// ends. Shares that are not mounted or do not answer in time are reported
// unavailable; a warning names them when they hold selected photo folders.
func (a *API) galleryStartNAS(nasFolder string, scan, videos bool) func(context.Context) []galleryNASResult {
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return func(context.Context) []galleryNASResult { return nil }
	}
	type pending struct {
		index    int
		done     chan galleryNASResult
		name     string
		explicit bool
	}
	results := make([]galleryNASResult, 0, len(mounts))
	waiting := []pending{}
	warning := func(explicit bool, name, state string) string {
		if !explicit {
			return ""
		}
		return fmt.Sprintf("NAS „%s“ %s", name, state)
	}
	for _, mount := range mounts {
		if !mount.Enabled {
			continue
		}
		name := galleryNASName(mount)
		explicit := mount.GalleryPathsConfigured && len(mount.GalleryPaths) > 0
		if mounted, err := connectivity.NASMounted(mount.ID); err != nil || !mounted {
			results = append(results, galleryNASResult{unavailable: true, warning: warning(explicit, name, "ist nicht verbunden")})
			continue
		}
		token, claimed := a.galleryClaimNAS(mount.ID)
		if !claimed {
			results = append(results, galleryNASResult{unavailable: true, warning: warning(explicit, name, "antwortet nicht")})
			continue
		}
		done := make(chan galleryNASResult, 1)
		waiting = append(waiting, pending{index: len(results), done: done, name: name, explicit: explicit})
		results = append(results, galleryNASResult{})
		go func(mount store.NASMount) {
			defer a.galleryReleaseNAS(mount.ID, token)
			result := galleryNASResult{sources: galleryNASSources(mount, nasFolder)}
			if scan {
				for _, source := range result.sources {
					source.Videos = videos
					result.albums = append(result.albums, galleryScanWithSubdirs(source, a.galleryIncludeSubdirs())...)
				}
			}
			done <- result
		}(mount)
	}
	return func(ctx context.Context) []galleryNASResult {
		for _, p := range waiting {
			// A finished share wins even when the deadline has passed too.
			select {
			case result := <-p.done:
				results[p.index] = result
				continue
			default:
			}
			select {
			case result := <-p.done:
				results[p.index] = result
			case <-ctx.Done():
				results[p.index] = galleryNASResult{unavailable: true, warning: warning(p.explicit, p.name, "antwortet nicht")}
			}
		}
		return results
	}
}

// galleryPluginSources is a declarative, opt-in registry. Community apps can
// only publish subfolders beneath their private photo-save directory. The
// manifest cannot name an absolute path, and the Admin must opt in separately.
func (a *API) galleryPluginSources() []gallerySource {
	manager := pluginAppManager()
	apps, err := manager.List()
	if err != nil {
		return nil
	}
	result := []gallerySource{}
	for _, app := range apps {
		if !app.Enabled || !app.Settings.GalleryPhotos || !pluginPhotoGranted(manager, app.ID) {
			continue
		}
		for _, directory := range pluginapps.GalleryDirectories(app.Manifest) {
			root, ok := manager.GalleryRoot(app.ID, directory.Path)
			if !ok {
				continue
			}
			name := directory.Name
			if name == "" {
				name = app.Name
			}
			result = append(result, gallerySource{
				ID: "plugin-" + app.ID, Name: app.Name, Root: root, Direct: true,
				AlbumKey: gallerySelectedKey(directory.Path), AlbumName: name,
			})
		}
	}
	return result
}

// Re-check at the point of reading each photo. Cached Gallery sources must
// never keep a disabled/uninstalled plugin publicly accessible.
func galleryPluginAllowed(sourceID, albumKey string) bool {
	if !strings.HasPrefix(sourceID, "plugin-") {
		return true
	}
	id := strings.TrimPrefix(sourceID, "plugin-")
	if !pluginapps.CheckID(id) {
		return false
	}
	manager := pluginAppManager()
	app, err := manager.Lookup(id)
	if err != nil || !app.Enabled || !app.Settings.GalleryPhotos || !pluginPhotoGranted(manager, id) {
		return false
	}
	// A path which was safe during list generation may become a symlink
	// before a later image read. Revalidate every ancestor for that album.
	for _, directory := range pluginapps.GalleryDirectories(app.Manifest) {
		if gallerySelectedKey(directory.Path) != albumKey {
			continue
		}
		_, ok := manager.GalleryRoot(id, directory.Path)
		return ok
	}
	return false
}

// gallerySources resolves all photo sources, bounded by gallerySourceTimeout.
func (a *API) gallerySources(nasFolder string) []gallerySource {
	if a == nil || a.Store == nil {
		return []gallerySource{}
	}
	collect := a.galleryStartNAS(nasFolder, false, false)
	list, _ := a.galleryLocalSources()
	list = append(list, a.galleryPluginSources()...)
	ctx, cancel := context.WithTimeout(context.Background(), gallerySourceTimeout)
	defer cancel()
	for _, result := range collect(ctx) {
		list = append(list, result.sources...)
	}
	return list
}

// gallerySourcesCached serves photo and page requests from the sources the
// last album list resolved, re-resolving at most once per galleryCacheTTL.
func (a *API) gallerySourcesCached(nasFolder string) []gallerySource {
	if sources, ok := a.galleryFreshSources(nasFolder); ok {
		return sources
	}
	a.gallery.refreshMu.Lock()
	defer a.gallery.refreshMu.Unlock()
	if sources, ok := a.galleryFreshSources(nasFolder); ok {
		return sources
	}
	sources := a.gallerySources(nasFolder)
	a.galleryRememberSources(nasFolder, sources)
	return sources
}

func (a *API) galleryFreshSources(nasFolder string) ([]gallerySource, bool) {
	a.gallery.mu.Lock()
	defer a.gallery.mu.Unlock()
	fresh := !a.gallery.sourcesAt.IsZero() && a.gallery.sourcesFolder == nasFolder &&
		time.Since(a.gallery.sourcesAt) < galleryCacheTTL
	return a.gallery.sources, fresh
}

func (a *API) galleryRememberSources(nasFolder string, sources []gallerySource) {
	a.gallery.mu.Lock()
	a.gallery.sources, a.gallery.sourcesFolder, a.gallery.sourcesAt = sources, nasFolder, time.Now()
	a.gallery.mu.Unlock()
}

// galleryForgetSources drops cached folders after a photo selection changed,
// so a deselected folder is not served any longer.
func (a *API) galleryForgetSources() {
	a.gallery.mu.Lock()
	a.gallery.sources, a.gallery.sourcesAt = nil, time.Time{}
	a.gallery.listings = nil
	a.gallery.fallback, a.gallery.fallbackAt = nil, time.Time{}
	a.gallery.mu.Unlock()
}

// galleryImageNames lists a folder's photos by name: regular files with a
// supported extension, no hidden files or symlinks, sorted, capped. It does
// not stat every file, which matters on SMB shares.
func galleryImageNames(dir string, videos bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && gallerySafeName(name) && galleryShows(name, videos) {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	if len(names) > galleryMaxPhotosPerAlbum {
		names = names[:galleryMaxPhotosPerAlbum]
	}
	return names, nil
}

func (a *API) galleryImageNamesCached(dir string, videos bool) ([]string, error) {
	key := dir
	if videos {
		key += "\x00videos"
	}
	a.gallery.mu.Lock()
	if listing, ok := a.gallery.listings[key]; ok && time.Since(listing.at) < galleryCacheTTL {
		a.gallery.mu.Unlock()
		return listing.names, nil
	}
	a.gallery.mu.Unlock()
	names, err := galleryImageNames(dir, videos)
	if err != nil {
		return nil, err
	}
	a.gallery.mu.Lock()
	if a.gallery.listings == nil || len(a.gallery.listings) >= 64 {
		a.gallery.listings = map[string]galleryListing{}
	}
	a.gallery.listings[key] = galleryListing{names: names, at: time.Now()}
	a.gallery.mu.Unlock()
	return names, nil
}

func galleryPhotosURL(sourceID, albumKey string) string {
	return "/api/gallery/album/" + url.PathEscape(sourceID) + "/" + url.PathEscape(albumKey)
}

// galleryImageURL checks one photo file and returns its URL. Only the URL
// carries a version marker, so a replaced photo is fetched afresh rather
// than shown from Qt's cache indefinitely.
func galleryImageURL(sourceID, albumKey, dir, name string) (string, bool) {
	if !gallerySafeName(name) || !galleryShows(name, true) {
		return "", false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", false
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > galleryFileLimit(name) {
		return "", false
	}
	return "/api/gallery/image/" + url.PathEscape(sourceID) + "/" + url.PathEscape(albumKey) + "/" +
		url.PathEscape(name) + "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10), true
}

func galleryFileLimit(name string) int64 {
	if galleryVideoName(name) {
		return galleryMaxVideo
	}
	return galleryMaxPhotoBytes
}

// galleryFolderItem is a photo or a clip of a folder.
func galleryFolderItem(name, uri string) galleryPhoto {
	return galleryPhoto{Title: galleryTitle(name), URL: uri, Video: galleryVideoName(name)}
}

func galleryTitle(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

// galleryCover is the first usable photo (a few tries, so one oversized or
// vanished file does not leave the album without cover).
func galleryCover(sourceID, albumKey, dir string, names []string) string {
	for tried, i := 0, 0; i < len(names) && tried < 5; i++ {
		if galleryVideoName(names[i]) {
			continue
		}
		tried++
		if uri, ok := galleryImageURL(sourceID, albumKey, dir, names[i]); ok {
			return uri
		}
	}
	return ""
}

func galleryFolderAlbum(source gallerySource, albumKey, name, dir string) (galleryAlbum, bool) {
	return galleryFolderAlbumWithSubdirs(source, albumKey, name, dir, false)
}

func galleryFolderAlbumWithSubdirs(source gallerySource, albumKey, name, dir string, recursive bool) (galleryAlbum, bool) {
	if recursive {
		photos := galleryNestedPhotos(dir, source.Videos)
		if len(photos) == 0 {
			return galleryAlbum{}, false
		}
		cover := ""
		for tried, i := 0, 0; i < len(photos) && tried < 5; i++ {
			if galleryVideoName(photos[i].name) {
				continue
			}
			tried++
			if u, ok := galleryNestedURL(source.ID, albumKey, dir, photos[i]); ok {
				cover = u
				break
			}
		}
		return galleryAlbum{Paged: true, PhotosURL: galleryPhotosURL(source.ID, albumKey),
			Source: source.ID, SourceName: source.Name, Name: name, Count: len(photos),
			Cover: cover, Photos: []galleryPhoto{}}, true
	}
	names, err := galleryImageNames(dir, source.Videos)
	if err != nil || len(names) == 0 {
		return galleryAlbum{}, false
	}
	return galleryAlbum{Paged: true, PhotosURL: galleryPhotosURL(source.ID, albumKey),
		Source: source.ID, SourceName: source.Name, Name: name, Count: len(names),
		Cover: galleryCover(source.ID, albumKey, dir, names), Photos: []galleryPhoto{}}, true
}

// Chosen directories are scanned directly (nonrecursive). Each selection
// produces exactly one gallery, even when its parent is also selected.
func galleryScanDirect(source gallerySource) []galleryAlbum {
	return galleryScanDirectWithSubdirs(source, false)
}
func galleryScanDirectWithSubdirs(source gallerySource, recursive bool) []galleryAlbum {
	if !galleryDir(source.Root) {
		return nil
	}
	album, ok := galleryFolderAlbumWithSubdirs(source, source.AlbumKey, source.AlbumName, source.Root, recursive)
	if !ok {
		return nil
	}
	album.ID = source.AlbumKey
	return []galleryAlbum{album}
}

func galleryScan(source gallerySource) []galleryAlbum {
	return galleryScanWithSubdirs(source, false)
}
func galleryScanWithSubdirs(source gallerySource, recursive bool) []galleryAlbum {
	if source.Direct {
		return galleryScanDirectWithSubdirs(source, recursive)
	}
	result := []galleryAlbum{}
	if !galleryDir(source.Root) {
		return result
	}
	folders, err := os.ReadDir(source.Root)
	if err != nil {
		return result
	}
	for _, folder := range folders {
		if len(result) >= galleryMaxAlbumsPerSource {
			break
		}
		name := folder.Name()
		if !gallerySafeName(name) || !folder.IsDir() || folder.Type()&os.ModeSymlink != 0 ||
			library.IsStorageSystemDirectory(name) {
			continue
		}
		path := filepath.Join(source.Root, name)
		if !galleryDir(path) {
			continue
		}
		if album, ok := galleryFolderAlbumWithSubdirs(source, name, name, path, recursive); ok {
			result = append(result, album)
		}
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name) })
	return result
}

// galleryAlbumDir maps an album key from a gallery URL to its folder: the
// selected folder itself for direct sources, a direct subfolder otherwise.
func galleryAlbumDir(sources []gallerySource, sourceID, album string) (string, bool) {
	if !gallerySafeName(sourceID) || !gallerySafeName(album) {
		return "", false
	}
	for _, source := range sources {
		if source.ID != sourceID {
			continue
		}
		if source.Direct {
			if album != source.AlbumKey {
				continue
			}
			return source.Root, galleryDir(source.Root)
		}
		if library.IsStorageSystemDirectory(album) {
			return "", false
		}
		folder := filepath.Join(source.Root, album)
		return folder, galleryDir(folder)
	}
	return "", false
}

// galleryFallbackWalk finds photos anywhere below the local Fotos folder,
// skipping hidden folders, symlinks, NAS/OS system folders and trees marked
// with .nomedia. Depth, folders and photos are bounded.
func galleryFallbackWalk(root string) []galleryFallbackPhoto {
	photos := []galleryFallbackPhoto{}
	if !galleryDir(root) {
		return photos
	}
	dirs := 0
	var walk func(dir, relative string, depth int)
	walk = func(dir, relative string, depth int) {
		if dirs >= galleryFallbackMaxDirs || len(photos) >= galleryFallbackMaxPhotos {
			return
		}
		dirs++
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if library.IsNoMediaMarker(entry.Name()) {
				return
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
		})
		subdirs := []string{}
		for _, entry := range entries {
			name := entry.Name()
			if !gallerySafeName(name) {
				continue
			}
			switch {
			case entry.IsDir() && entry.Type()&os.ModeSymlink == 0:
				if depth < galleryFallbackMaxDepth && !library.IsStorageSystemDirectory(name) &&
					len(path.Join(relative, name)) <= 512 {
					subdirs = append(subdirs, name)
				}
			case entry.Type().IsRegular() && gallerySupported(name) && len(photos) < galleryFallbackMaxPhotos:
				photos = append(photos, galleryFallbackPhoto{dir: relative, name: name})
			}
		}
		for _, sub := range subdirs {
			walk(filepath.Join(dir, sub), path.Join(relative, sub), depth+1)
		}
	}
	walk(root, "", 0)
	return photos
}

func (a *API) galleryFallbackPhotos() (string, []galleryFallbackPhoto) {
	root := a.galleryLocalDir()
	a.gallery.mu.Lock()
	if a.gallery.fallbackRoot == root && !a.gallery.fallbackAt.IsZero() && time.Since(a.gallery.fallbackAt) < galleryCacheTTL {
		photos := a.gallery.fallback
		a.gallery.mu.Unlock()
		return root, photos
	}
	a.gallery.mu.Unlock()
	photos := galleryFallbackWalk(root)
	a.gallery.mu.Lock()
	a.gallery.fallbackRoot, a.gallery.fallback, a.gallery.fallbackAt = root, photos, time.Now()
	a.gallery.mu.Unlock()
	return root, photos
}

// galleryFallbackDir resolves the folder key of a fallback photo URL below
// the local Fotos folder, segment by segment and without symlinks.
func (a *API) galleryFallbackDir(key string) (string, bool) {
	relative, ok := galleryDecodeKey(key)
	if !ok || store.ValidateGalleryLocalFolders([]string{relative}) != nil {
		return "", false
	}
	current := a.galleryLocalDir()
	if !galleryDir(current) {
		return "", false
	}
	if relative == "" {
		return current, true
	}
	for _, part := range strings.Split(relative, "/") {
		if library.IsStorageSystemDirectory(part) {
			return "", false
		}
		current = filepath.Join(current, part)
		if !galleryDir(current) {
			return "", false
		}
	}
	return current, true
}

// galleryFallbackAlbum is what the gallery and the photo screensaver show
// when their sources are unavailable: every photo below the local Fotos
// folder, or else the first local album.
func (a *API) galleryFallbackAlbum(local []galleryAlbum) *galleryAlbum {
	root, photos := a.galleryFallbackPhotos()
	if len(photos) == 0 {
		if len(local) == 0 {
			return nil
		}
		album := local[0]
		album.Fallback = true
		return &album
	}
	cover := ""
	for i := 0; i < len(photos) && i < 5 && cover == ""; i++ {
		photo := photos[i]
		cover, _ = galleryImageURL(galleryFallbackSource, gallerySelectedKey(photo.dir),
			filepath.Join(root, filepath.FromSlash(photo.dir)), photo.name)
	}
	return &galleryAlbum{ID: galleryFallbackAlbumKey, Paged: true, Fallback: true,
		PhotosURL: galleryPhotosURL(galleryFallbackSource, galleryFallbackAlbumKey),
		Source:    galleryFallbackSource, SourceName: "Box", Name: a.galleryText(galleryFallbackNames),
		Count: len(photos), Cover: cover, Photos: []galleryPhoto{}}
}

func galleryPageBounds(page, size, total int) (int, int) {
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	return start, end
}

func (a *API) galleryIncludeSubdirs() bool {
	if a.Store == nil {
		return false
	}
	settings, _, err := a.Store.LoadBoxSettings()
	return err == nil && settings.Services.Gallery.SlideshowIncludeSubdirs
}

func (a *API) galleryPhotoPage(sourceID, album, nasFolder string, page, size int, videos bool) (map[string]any, bool) {
	photos := []galleryPhoto{}
	if sourceID == galleryFallbackSource {
		if album != galleryFallbackAlbumKey {
			return nil, false
		}
		root, all := a.galleryFallbackPhotos()
		start, end := galleryPageBounds(page, size, len(all))
		for _, photo := range all[start:end] {
			key := gallerySelectedKey(photo.dir)
			if uri, ok := galleryImageURL(sourceID, key, filepath.Join(root, filepath.FromSlash(photo.dir)), photo.name); ok {
				photos = append(photos, galleryPhoto{Title: galleryTitle(photo.name), URL: uri})
			}
		}
		return map[string]any{"photos": photos, "page": page, "total": len(all), "has_more": end < len(all)}, true
	}
	dir, ok := galleryAlbumDir(a.gallerySourcesCached(nasFolder), sourceID, album)
	if !ok {
		return nil, false
	}
	if a.galleryIncludeSubdirs() {
		all := galleryNestedPhotos(dir, videos)
		start, end := galleryPageBounds(page, size, len(all))
		for _, photo := range all[start:end] {
			if imageURL, ok := galleryNestedURL(sourceID, album, dir, photo); ok {
				photos = append(photos, galleryFolderItem(photo.name, imageURL))
			}
		}
		return map[string]any{"photos": photos, "page": page, "total": len(all), "has_more": end < len(all)}, true
	}
	names, err := a.galleryImageNamesCached(dir, videos)
	if err != nil {
		return nil, false
	}
	start, end := galleryPageBounds(page, size, len(names))
	for _, name := range names[start:end] {
		if uri, ok := galleryImageURL(sourceID, album, dir, name); ok {
			photos = append(photos, galleryFolderItem(name, uri))
		}
	}
	return map[string]any{"photos": photos, "page": page, "total": len(names), "has_more": end < len(names)}, true
}

// galleryPageParams reads ?page= and ?size= with the same limits for all
// sources.
func galleryPageParams(r *http.Request) (int, int, bool) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = galleryDefaultPageSize
	}
	return page, size, page <= 100000
}

type galleryImmichResult struct {
	albums []galleryAlbum
	err    error
}

func (a *API) registerGalleryRoutes(mux *http.ServeMux) {
	a.registerGalleryImmichRoutes(mux)
	a.registerGalleryNextcloudRoutes(mux)
	a.registerGalleryPhotoprismRoutes(mux)
	a.registerGallerySynologyRoutes(mux)
	a.registerGalleryICloudRoutes(mux)
	a.registerGalleryVideoRoutes(mux)
	a.registerGalleryLocalRoutes(mux)
	mux.HandleFunc("GET /api/gallery/albums", func(w http.ResponseWriter, r *http.Request) {
		enabled, nasFolder := a.gallerySettings()
		if !enabled {
			http.NotFound(w, r)
			return
		}
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// NAS shares and Immich are asked in parallel and at most
		// gallerySourceTimeout long; the local folders are read meanwhile.
		ctx, cancel := context.WithTimeout(r.Context(), gallerySourceTimeout)
		defer cancel()
		videos := a.galleryWantsVideos(r)
		var immich chan galleryImmichResult
		if settings.Services.Gallery.ImmichEnabled {
			immich = make(chan galleryImmichResult, 1)
			go func() {
				albums, err := a.galleryImmichAlbums(ctx, videos)
				immich <- galleryImmichResult{albums: albums, err: err}
			}()
		}
		var nextcloud chan galleryImmichResult
		if login, active := a.nextcloudActive(); active {
			nextcloud = make(chan galleryImmichResult, 1)
			go func() {
				albums, err := a.galleryNextcloudAlbums(ctx, login)
				nextcloud <- galleryImmichResult{albums: albums, err: err}
			}()
		}
		var photoprism chan galleryImmichResult
		if cfg, active := a.photoprismActive(); active {
			photoprism = make(chan galleryImmichResult, 1)
			go func() {
				albums, err := a.galleryPhotoprismAlbums(ctx, cfg)
				photoprism <- galleryImmichResult{albums: albums, err: err}
			}()
		}
		var synology chan galleryImmichResult
		if cfg, active := a.synologyActive(); active {
			synology = make(chan galleryImmichResult, 1)
			go func() {
				albums, err := a.gallerySynologyAlbums(ctx, cfg)
				synology <- galleryImmichResult{albums: albums, err: err}
			}()
		}
		var icloud chan galleryImmichResult
		if cfg, active := a.icloudActive(); active {
			icloud = make(chan galleryImmichResult, 1)
			go func() {
				albums, err := a.galleryICloudAlbums(ctx, cfg)
				icloud <- galleryImmichResult{albums: albums, err: err}
			}()
		}
		collectNAS := a.galleryStartNAS(nasFolder, true, videos)
		local, localExplicit := a.galleryLocalSources()
		for i := range local {
			local[i].Videos = videos
		}
		pluginSources := a.galleryPluginSources()
		sources := append([]gallerySource{}, local...)
		sources = append(sources, pluginSources...)
		albums := []galleryAlbum{}
		for _, source := range local {
			albums = append(albums, galleryScanWithSubdirs(source, a.galleryIncludeSubdirs())...)
		}
		localAlbums := len(albums)
		for _, source := range pluginSources {
			// Plugin galleries are direct albums; generated photo names remain
			// private until the Admin explicitly enables gallery publication.
			albums = append(albums, galleryScanDirect(source)...)
		}
		warnings := []string{}
		unavailable := false
		for _, result := range collectNAS(ctx) {
			albums = append(albums, result.albums...)
			sources = append(sources, result.sources...)
			unavailable = unavailable || result.unavailable
			if result.warning != "" {
				warnings = append(warnings, result.warning)
			}
		}
		a.galleryRememberSources(nasFolder, sources)
		if immich != nil {
			// galleryImmichAlbums honours ctx, so this ends by the deadline.
			if result := <-immich; result.err != nil {
				unavailable = true
				warnings = append(warnings, immichWarning(result.err))
			} else {
				albums = append(albums, result.albums...)
			}
		}
		if nextcloud != nil {
			if result := <-nextcloud; result.err != nil {
				unavailable = true
				warnings = append(warnings, result.err.Error())
			} else {
				albums = append(albums, result.albums...)
			}
		}
		if photoprism != nil {
			if result := <-photoprism; result.err != nil {
				unavailable = true
				warnings = append(warnings, result.err.Error())
			} else {
				albums = append(albums, result.albums...)
			}
		}
		if synology != nil {
			if result := <-synology; result.err != nil {
				unavailable = true
				warnings = append(warnings, result.err.Error())
			} else {
				albums = append(albums, result.albums...)
			}
		}
		if icloud != nil {
			result := <-icloud
			if result.err != nil {
				unavailable = true
				warnings = append(warnings, result.err.Error())
			}
			albums = append(albums, result.albums...)
		}
		// The fallback joins the list when a source is unavailable (or there
		// is nothing at all, unless local photos were deliberately
		// deselected) and the box's own photos are not listed anyway. The
		// screensaver always gets it separately.
		fallback := a.galleryFallbackAlbum(albums[:localAlbums])
		if fallback != nil && localAlbums == 0 && (unavailable || (len(albums) == 0 && !localExplicit)) {
			albums = append([]galleryAlbum{*fallback}, albums...)
		}
		jsonResponse(w, http.StatusOK, map[string]any{"albums": albums, "fallback": fallback, "warnings": warnings,
			"slideshow_interval_seconds": settings.Services.Gallery.SlideshowIntervalSeconds,
			"slideshow_fade_tenths":      settings.Services.Gallery.SlideshowFadeTenths,
			"slideshow_include_subdirs":  settings.Services.Gallery.SlideshowIncludeSubdirs,
			"slideshow_shuffle":          settings.Services.Gallery.SlideshowShuffle,
			"slideshow_motion":           settings.Services.Gallery.SlideshowMotion,
			"portrait_zoom":              settings.Services.Gallery.PortraitZoom})
	})
	mux.HandleFunc("GET /api/gallery/album/{source}/{album}", func(w http.ResponseWriter, r *http.Request) {
		enabled, nasFolder := a.gallerySettings()
		sourceID, album := r.PathValue("source"), r.PathValue("album")
		if !enabled || !galleryPluginAllowed(sourceID, album) || !gallerySafeName(sourceID) || !gallerySafeName(album) {
			http.NotFound(w, r)
			return
		}
		page, size, ok := galleryPageParams(r)
		if !ok {
			problem(w, http.StatusBadRequest, fmt.Errorf("page too large"))
			return
		}
		result, found := a.galleryPhotoPage(sourceID, album, nasFolder, page, size, a.galleryWantsVideos(r))
		if !found {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /api/gallery/image/{source}/{album}/{file}", func(w http.ResponseWriter, r *http.Request) {
		enabled, nasFolder := a.gallerySettings()
		if !enabled {
			http.NotFound(w, r)
			return
		}
		sourceID, album, name := r.PathValue("source"), r.PathValue("album"), r.PathValue("file")
		if !galleryPluginAllowed(sourceID, album) || !gallerySafeName(sourceID) || !gallerySafeName(album) || !gallerySafeName(name) || !galleryShows(name, a.galleryVideos()) {
			http.NotFound(w, r)
			return
		}
		var folder string
		var ok bool
		if sourceID == galleryFallbackSource {
			folder, ok = a.galleryFallbackDir(album)
		} else {
			folder, ok = galleryAlbumDir(a.gallerySourcesCached(nasFolder), sourceID, album)
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Anchor the file access to the selected album, not the user-supplied
		// subdirectory. A later symlink replacement cannot escape this root.
		before, err := os.Lstat(folder)
		if err != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(folder)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer root.Close()
		opened, err := root.Stat(".")
		if err != nil || !os.SameFile(before, opened) {
			http.NotFound(w, r)
			return
		}
		relative := name
		if subdir := r.URL.Query().Get("subdir"); subdir != "" {
			if sourceID == galleryFallbackSource || !a.galleryIncludeSubdirs() {
				http.NotFound(w, r)
				return
			}
			if _, ok := gallerySafeSubdir(folder, subdir); !ok {
				http.NotFound(w, r)
				return
			}
			relative = filepath.Join(filepath.FromSlash(subdir), name)
		}
		info, err := root.Lstat(relative)
		if err == nil && info.Mode().IsRegular() && info.Size() <= galleryFileLimit(name) {
			f, err := root.Open(relative)
			if err == nil {
				defer f.Close()
				if actual, err := f.Stat(); err == nil && actual.Mode().IsRegular() && os.SameFile(info, actual) && actual.Size() <= galleryFileLimit(name) {
					w.Header().Set("Cache-Control", "private, max-age=300")
					w.Header().Set("X-Content-Type-Options", "nosniff")
					if strings.EqualFold(filepath.Ext(name), ".webp") {
						writeGalleryPicture(w, r, f) // the display cannot show it
						return
					}
					http.ServeContent(w, r, name, actual.ModTime(), f)
					return
				}
			}
		}
		http.NotFound(w, r)
	})
}

var galleryLauncherTitles = map[string]string{"de": "Fotogalerie", "en": "Photo gallery", "es": "Galería de fotos",
	"fr": "Galerie photo", "it": "Galleria foto", "nl": "Fotogalerij", "sv": "Fotogalleri"}
var galleryLauncherSubtitles = map[string]string{"de": "Fotoalben", "en": "Photo albums",
	"es": "Álbumes de fotos", "fr": "Albums photo", "it": "Album fotografici",
	"nl": "Fotoalbums", "sv": "Fotoalbum"}

func (a *API) galleryItemsForRow(row HomeRowConfig) []HomeItem {
	enabled, _ := a.gallerySettings()
	if !enabled {
		return []HomeItem{}
	}
	return []HomeItem{{ID: "gallery-" + row.ID, Kind: "gallery-app", Title: a.galleryText(galleryLauncherTitles),
		Subtitle: a.galleryText(galleryLauncherSubtitles), Cover: "/admin/icons/providers/gallery.png",
		Provider: "gallery", OfflineAvailable: true, Capabilities: CapabilitiesForKind("gallery-app")}}
}
