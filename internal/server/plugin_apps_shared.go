package server

// App-scoped, read-only import folders in the owner-managed SMB share.
// Apps receive directory entries and file contents, never host filesystem paths.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"mupibox/internal/pluginapps"
)

const (
	pluginSharedDirectory          = "/srv/mupibox/CommunityApps"
	maxPluginSharedFileBytes int64 = 8 << 20
	maxPluginSharedEntries         = 512
)

var pluginSharedExtensions = map[string]bool{
	".json": true, ".txt": true, ".svg": true, ".png": true,
	".jpg": true, ".jpeg": true, ".webp": true, ".gif": true,
	".mp3": true, ".ogg": true, ".wav": true, ".webm": true, ".pdf": true,
}

type pluginSharedEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	IsDir    bool      `json:"isDir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

func pluginSharedRoot() string {
	if folder := strings.TrimSpace(os.Getenv("MUPIBOX_PLUGIN_SHARED_ROOT")); folder != "" {
		return folder // Only the trusted host process controls environment variables.
	}
	return pluginSharedDirectory
}

func cleanPluginSharedPath(value string, allowRoot bool) (string, error) {
	if value == "" && allowRoot {
		return ".", nil
	}
	if value == "" || len(value) > 240 || !utf8.ValidString(value) ||
		strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\\\x00:") {
		return "", errors.New("invalid shared asset path")
	}
	parts := strings.Split(value, "/")
	if len(parts) > 9 {
		return "", errors.New("shared asset path too deep")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." ||
			strings.HasPrefix(part, ".") || strings.ContainsFunc(part, func(r rune) bool { return r < 32 || r == 127 }) {
			return "", errors.New("invalid shared asset component")
		}
	}
	if path.Clean(value) != value {
		return "", errors.New("noncanonical shared asset path")
	}
	return value, nil
}

// pluginSharedPolicy binds every read to the enabled app's *installed*
// manifest. Legacy, already-shipped books/photo apps retain only their
// documented directories. Unknown apps without declarations get no SMB
// access (rather than an implicit arbitrary-folder grant).
func pluginSharedPolicy(manager *pluginapps.Manager, id string) ([]string, bool) {
	app, err := manager.Lookup(id)
	if err != nil || !app.Enabled {
		return nil, false
	}
	permitted := false
	effective, err := manager.EffectivePermissions(id)
	if err != nil {
		return nil, false
	}
	for _, permission := range effective {
		if permission == "shared-assets" {
			permitted = true
			break
		}
	}
	if !permitted {
		return nil, false
	}
	if len(app.SharedDirectories) > 0 {
		return app.SharedDirectories, true
	}
	switch id {
	case "community.buecherkiste":
		return []string{"books"}, true
	case "community.fotospass":
		return []string{"accessoires"}, true
	default:
		return nil, true
	}
}

// preparePluginSharedDirectories creates only the approved namespace tree
// for a trusted install/startup operation. Every path component is opened
// without following symlinks. A plugin itself has no write API.
func preparePluginSharedDirectories(manager *pluginapps.Manager, id string) error {
	directories, permitted := pluginSharedPolicy(manager, id)
	if !permitted || len(directories) == 0 {
		return nil
	}
	return createPluginSharedDirectories(id, directories)
}

func createPluginSharedDirectories(id string, directories []string) error {
	if !pluginapps.CheckID(id) {
		return os.ErrPermission
	}
	rootFD, err := unix.Open(pluginSharedRoot(),
		unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if os.IsNotExist(err) {
		// An inactive or not-yet-provisioned Samba share is not a plugin
		// install failure. The system installer creates this share root.
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	for _, directory := range directories {
		if !pluginapps.ValidSharedDirectory(directory) {
			return os.ErrPermission
		}
		parts := append([]string{id}, strings.Split(directory, "/")...)
		currentFD := rootFD
		for _, part := range parts {
			if err := unix.Mkdirat(currentFD, part, 0775); err != nil && !errors.Is(err, unix.EEXIST) {
				if currentFD != rootFD {
					unix.Close(currentFD)
				}
				return err
			}
			nextFD, err := unix.Openat(currentFD, part,
				unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if currentFD != rootFD {
				unix.Close(currentFD)
			}
			if err != nil {
				return err
			}
			currentFD = nextFD
		}
		if currentFD != rootFD {
			unix.Close(currentFD)
		}
	}
	return nil
}

// Listing an ancestor of a declared folder is allowed, but its entries
// are filtered so sibling directories remain completely invisible.
func pluginSharedPathAllowed(relative string, directories []string, listing bool) bool {
	if relative == "." && listing {
		return len(directories) > 0
	}
	for _, directory := range directories {
		if relative == directory || strings.HasPrefix(relative, directory+"/") {
			return true
		}
		if listing && strings.HasPrefix(directory, relative+"/") {
			return true
		}
	}
	return false
}

func openPluginSharedRoot(id string) (*os.Root, error) {
	if !pluginapps.CheckID(id) {
		return nil, os.ErrPermission
	}
	// Pin the exact app directory without following the final symlink. A
	// malicious Samba user must not be able to swap the app folder between
	// a path check and open and redirect reads into a neighbouring app.
	rootFD, err := unix.Open(pluginSharedRoot(),
		unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFD)
	descriptor, err := unix.Openat(rootFD, id,
		unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(descriptor)
	// /proc/self/fd pins the already verified directory even across renames.
	// os.Root enforces RESOLVE_IN_ROOT for all nested paths and disallows
	// escapes through symlinks within the app's own directory.
	return os.OpenRoot("/proc/self/fd/" + strconv.Itoa(descriptor))
}

func checkPluginSharedComponents(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(name, "/") {
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
		info, err := root.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return os.ErrPermission
		}
	}
	return nil
}

func pluginSharedList(id, directory string, allowed []string) ([]pluginSharedEntry, string, bool, error) {
	relative, err := cleanPluginSharedPath(directory, true)
	if err != nil {
		return nil, "", false, err
	}
	if !pluginSharedPathAllowed(relative, allowed, true) {
		return nil, "", false, os.ErrPermission
	}
	root, err := openPluginSharedRoot(id)
	if os.IsNotExist(err) {
		return []pluginSharedEntry{}, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	defer root.Close()
	if err := checkPluginSharedComponents(root, relative); os.IsNotExist(err) {
		return []pluginSharedEntry{}, "", false, nil
	} else if err != nil {
		return nil, "", false, err
	}
	f, err := root.Open(relative)
	if err != nil {
		return nil, "", false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.IsDir() {
		return nil, "", false, errors.New("not a shared directory")
	}
	entries, err := f.ReadDir(maxPluginSharedEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", false, err
	}
	result := make([]pluginSharedEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if _, err := cleanPluginSharedPath(name, false); err != nil {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil || !(info.IsDir() || (info.Mode().IsRegular() && pluginSharedExtensions[strings.ToLower(path.Ext(name))])) {
			continue
		}
		location := name
		if relative != "." {
			location = relative + "/" + name
		}
		if !pluginSharedPathAllowed(location, allowed, true) {
			continue
		}
		if info.Mode().IsRegular() && info.Size() > maxPluginSharedFileBytes {
			continue
		}
		result = append(result, pluginSharedEntry{
			Name: name, Path: location, IsDir: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UTC(),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	if len(result) > maxPluginSharedEntries {
		result = result[:maxPluginSharedEntries]
	}
	digest, _ := json.Marshal(result)
	sha := sha256.Sum256(digest)
	return result, hex.EncodeToString(sha[:12]), len(entries) > maxPluginSharedEntries, nil
}

func pluginSharedRead(id, asset string, allowed []string) ([]byte, string, error) {
	relative, err := cleanPluginSharedPath(asset, false)
	if err != nil || !pluginSharedExtensions[strings.ToLower(path.Ext(relative))] {
		return nil, "", os.ErrPermission
	}
	if !pluginSharedPathAllowed(relative, allowed, false) {
		return nil, "", os.ErrPermission
	}
	root, err := openPluginSharedRoot(id)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	if err := checkPluginSharedComponents(root, relative); err != nil {
		return nil, "", err
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxPluginSharedFileBytes {
		return nil, "", os.ErrPermission
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPluginSharedFileBytes+1))
	if err != nil || len(data) > int(maxPluginSharedFileBytes) {
		return nil, "", os.ErrPermission
	}
	mimeType := mime.TypeByExtension(strings.ToLower(path.Ext(relative)))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if path.Ext(relative) == ".svg" {
		mimeType = "image/svg+xml"
	}
	return data, mimeType, nil
}

func (a *API) handlePluginSharedList(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, raw []byte) {
	allowed, permitted := pluginSharedPolicy(manager, id)
	if !permitted || len(allowed) == 0 {
		problem(w, 403, errors.New("shared-assets requires approved app-specific directories"))
		return
	}
	a.servePluginSharedList(w, id, raw, allowed)
}

func (a *API) servePluginSharedList(w http.ResponseWriter, id string, raw []byte, allowed []string) {
	var input struct {
		Method  string `json:"method"`
		Payload struct {
			Path string `json:"path"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || input.Method != "shared.list" {
		problem(w, 400, errors.New("invalid shared.list request"))
		return
	}
	entries, revision, truncated, err := pluginSharedList(id, input.Payload.Path, allowed)
	if err != nil {
		problem(w, 400, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"entries": entries, "revision": revision, "truncated": truncated})
}

func (a *API) handlePluginSharedRead(w http.ResponseWriter, manager *pluginapps.Manager, id, asset string) {
	allowed, permitted := pluginSharedPolicy(manager, id)
	if !permitted || len(allowed) == 0 {
		problem(w, 403, errors.New("shared-assets requires approved app-specific directories"))
		return
	}
	a.servePluginSharedRead(w, id, asset, allowed)
}

func (a *API) servePluginSharedRead(w http.ResponseWriter, id, asset string, allowed []string) {
	data, media, err := pluginSharedRead(id, asset, allowed)
	if err != nil {
		problem(w, 404, errors.New("shared asset unavailable"))
		return
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "attachment")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}
