package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

const defaultPluginAppsDir = pluginapps.NotesAppsDir

// Chromium can composite a sandboxed iframe with an opaque dark canvas even
// when both the app document and the trusted touch runner request transparent.
// Render only the allowlisted current wallpaper *inside* that iframe's root
// document, behind the app controls, without granting same-origin privileges.
var pluginSystemWallpaperPath = regexp.MustCompile(`^/(?:api/background/(?:theme/[a-z0-9-]+\.(?:png|jpe?g)|custom|gallery-[a-z0-9-]+)|api/themes/[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+/assets/assets/[a-zA-Z0-9_./-]+\.(?:png|jpe?g|webp))$`)
var pluginSystemWallpaperRevision = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

// A CSP host-source is a token, not arbitrary request header text.
// Reject delimiters and userinfo before embedding the authority in policy
// or generated CSS. Preserve supported LAN names and IPv4/IPv6 literals.
var pluginHostName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func validPluginAssetHost(host string) bool {
	if len(host) == 0 || len(host) > 300 || strings.IndexFunc(host, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-:[]", r))
	}) >= 0 {
		return false
	}
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	name := u.Hostname()
	if name == "" || (!pluginHostName.MatchString(name) && net.ParseIP(name) == nil) {
		return false
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return false
		}
	} else if strings.HasSuffix(host, ":") {
		return false
	}
	// IPv6 authorities must use brackets.
	if strings.Contains(name, ":") && !strings.HasPrefix(host, "[") {
		return false
	}
	return true
}

func pluginWallpaperForFrame(raw string) (string, bool) {
	if len(raw) == 0 || len(raw) > 250 {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Fragment != "" ||
		u.RawPath != "" || path.Clean(u.Path) != u.Path || !pluginSystemWallpaperPath.MatchString(u.Path) {
		return "", false
	}
	if u.RawQuery != "" {
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil || len(values) != 1 || len(values["r"]) != 1 ||
			!pluginSystemWallpaperRevision.MatchString(values["r"][0]) {
			return "", false
		}
		return u.Path + "?r=" + url.QueryEscape(values["r"][0]), true
	}
	return u.Path, true
}

// Returns the exact safe image source for the iframe CSP and an injected
// CSS declaration. The sandbox cannot access Admin routes or file:// paths.
func pluginWallpaperFrameStyle(host, path, adjustment string) (string, string) {
	if !validPluginAssetHost(host) {
		return "", ""
	}
	safePath, ok := pluginWallpaperForFrame(path)
	if !ok {
		return "", ""
	}
	path = safePath
	bgURL := "http://" + host + path
	image := "url(" + strconv.Quote(bgURL) + ")"
	if n, err := strconv.Atoi(adjustment); err == nil && n != 0 {
		if n > 80 {
			n = 80
		}
		if n < -80 {
			n = -80
		}
		alpha := float64(n) / 100
		channel := "255,255,255"
		if n < 0 {
			alpha = -alpha
			channel = "0,0,0"
		}
		overlay := fmt.Sprintf("linear-gradient(rgba(%s,%.2f),rgba(%s,%.2f))", channel, alpha, channel, alpha)
		image = overlay + "," + image
	}
	style := `<style data-mupibox-system-wallpaper="true">html:root{background-image:` + image +
		`!important;background-size:cover!important;background-position:center center!important;background-repeat:no-repeat!important;background-attachment:fixed!important}</style>`
	return "http://" + host + strings.SplitN(path, "?", 2)[0], style
}

var pluginAppManagersMu sync.Mutex
var pluginAppManagers sync.Map // canonical install root => one synchronized package manager

// Replaceable in isolated tests; no user-controlled catalog URL in production.
var newPluginAppCatalogService = pluginapps.NewCatalogService

// Community Apps have their own service switch. NormalizeBoxSettings migrates
// installations which previously shared the native Games switch.
func (a *API) communityAppsEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Services.CommunityApps != nil && settings.Services.CommunityApps.Enabled
}

// PluginAppsDir is where community apps and their data live.
func PluginAppsDir() string {
	if root := strings.TrimSpace(os.Getenv("MUPIBOX_PLUGIN_APPS_DIR")); root != "" {
		return root
	}
	return defaultPluginAppsDir
}

func pluginAppManager() *pluginapps.Manager {
	root := PluginAppsDir()
	if existing, ok := pluginAppManagers.Load(root); ok {
		return existing.(*pluginapps.Manager)
	}
	// One creator: a second one would take a running installation for a leftover.
	pluginAppManagersMu.Lock()
	defer pluginAppManagersMu.Unlock()
	if existing, ok := pluginAppManagers.Load(root); ok {
		return existing.(*pluginapps.Manager)
	}
	manager := &pluginapps.Manager{Root: root}
	manager.Recover()
	pluginAppManagers.Store(root, manager)
	return manager
}

// Replacing or removing an app invalidates its parent-granted camera trust.
// Do this before the filesystem change, failing closed if settings cannot be saved.
func (a *API) revokePluginCameraApproval(id string) error {
	if a.Store == nil {
		return errors.New("box settings unavailable")
	}
	settings, err := a.currentSettings()
	if err != nil {
		return err
	}
	kept := make([]string, 0, len(settings.ParentalControl.CameraApprovedApps))
	changed := false
	for _, approved := range settings.ParentalControl.CameraApprovedApps {
		if approved == id {
			changed = true
			continue
		}
		kept = append(kept, approved)
	}
	if !changed {
		return nil
	}
	settings.ParentalControl.CameraApprovedApps = kept
	return a.Store.SaveBoxSettings(settings)
}

// communityCatalogLikes migrates the previously used JSON votes into the
// backed-up SQLite database exactly once. An initialized empty set must not
// import stale votes from the old file again after a deliberate unlike.
func (a *API) communityCatalogLikes(manager *pluginapps.Manager) (map[string]bool, error) {
	if a.Store == nil {
		return nil, errors.New("MuPiBox database unavailable")
	}
	likes, initialized, err := a.Store.LoadCatalogLikes()
	if err != nil || initialized {
		return likes, err
	}
	legacy, err := pluginapps.LoadCatalogLikes(manager.Root)
	if err != nil {
		return nil, fmt.Errorf("read legacy catalog likes: %w", err)
	}
	return a.Store.InitializeCatalogLikes(legacy)
}

func (a *API) registerPluginAppsRoutes(mux *http.ServeMux) {
	manager := pluginAppManager()
	// An NG update may add shared folder declarations to already installed
	// apps. Provision only approved paths, preserving all existing content.
	if installed, err := manager.List(); err == nil {
		for _, app := range installed {
			if err := preparePluginSharedDirectories(manager, app.ID); err != nil {
				log.Printf("CommunityApps: cannot prepare app %s: %v", app.ID, err)
			}
		}
	}
	a.registerPluginAppsTouchRoutes(mux, manager)
	webShares := a.registerPluginAppsShareRoutes(mux, manager)
	a.webShares.Store(webShares)
	a.registerPluginAutostartRoutes(mux, manager)
	a.registerPluginAdminSettingsRoutes(mux, manager)
	a.registerPluginAdminPageRoutes(mux, manager)
	a.registerPluginAppGrantRoutes(mux, manager)
	a.registerPluginAppSecurityRoutes(mux, manager)
	a.registerCommunityLinksRoutes(mux)
	a.registerChildHARoutes(mux)
	a.registerIntegrationRoutes(mux, manager)
	a.registerPluginPrerequisiteRoutes(mux)
	catalogService := newPluginAppCatalogService()
	catalogService.HostVersion = a.Version
	catalogService.AllowNotes = func() bool {
		return manager.Root == pluginapps.NotesAppsDir && qtguest.Available()
	}
	a.registerPluginRatingRoutes(mux, catalogService)
	a.registerPluginIconRoute(mux, catalogService)
	a.registerPluginUpdateRoutes(mux, catalogService, manager)
	mux.HandleFunc("GET /api/admin/plugin-apps/catalog", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		maxAge := pluginCatalogMaxAge
		if r.URL.Query().Get("fresh") == "1" {
			maxAge = 0
		}
		catalog, err := catalogService.Cached(r.Context(), maxAge)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, catalog)
	})
	// A like is a single local vote per box, backed up with the SQLite state.
	// It is deliberately not sent to our statistics endpoint or third parties.
	mux.HandleFunc("GET /api/admin/plugin-apps/catalog/likes", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		likes, err := a.communityCatalogLikes(manager)
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"likes": likes})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/catalog/{id}/like", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		if !pluginapps.CheckID(id) {
			problem(w, 400, errors.New("invalid app id"))
			return
		}
		var input struct {
			Liked *bool `json:"liked"`
		}
		decoder := json.NewDecoder(io.LimitReader(r.Body, 512))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Liked == nil {
			problem(w, 400, errors.New("liked must be a boolean"))
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			problem(w, 400, errors.New("unexpected additional JSON"))
			return
		}
		if _, err := a.communityCatalogLikes(manager); err != nil {
			problem(w, 500, err)
			return
		}
		likes, err := a.Store.SetCatalogLike(id, *input.Liked)
		if err != nil {
			problem(w, 500, err)
			return
		}
		// Keep the legacy file current for safe rollback to an older release.
		// SQLite remains canonical even when the optional mirror cannot be written.
		if _, err := pluginapps.SetCatalogLike(manager.Root, id, *input.Liked); err != nil {
			log.Printf("CommunityApps: cannot mirror catalog likes to legacy JSON: %v", err)
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"likes": likes})
	})
	// Download and inspect the authenticated official package BEFORE owner
	// consent, so permission reasons and Admin-only filesystem capabilities
	// are visible at the installation decision, not after installation.
	mux.HandleFunc("GET /api/admin/community-plugin-catalog/{id}/details", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) || !a.adminAuthenticated(r) {
			problem(w, http.StatusForbidden, errors.New("authenticated Admin required"))
			return
		}
		id := r.PathValue("id")
		if !pluginapps.CheckID(id) {
			problem(w, http.StatusNotFound, errors.New("unknown app"))
			return
		}
		catalog, err := catalogService.Cached(r.Context(), pluginCatalogMaxAge)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		entry, found := catalog.Find(id)
		if !found {
			problem(w, http.StatusNotFound, errors.New("app not in official catalog"))
			return
		}
		if entry.Incompatible {
			problem(w, http.StatusConflict, pluginapps.ErrIncompatible)
			return
		}
		packageBytes, err := catalogService.Download(r.Context(), entry)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if err := pluginapps.CheckHost(packageBytes, a.Version); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		manifest, err := pluginapps.InspectCatalog(packageBytes, entry)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"id": manifest.ID, "name": manifest.Name,
			"version": manifest.Version, "sha256": entry.SHA256,
			"permissions": manifest.Permissions, "permissionReasons": manifest.PermissionReasons,
			"admin": manifest.Admin})
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/catalog/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		if !pluginapps.CheckID(id) {
			problem(w, 404, errors.New("unknown catalog app"))
			return
		}
		var input struct {
			Version             string   `json:"version"`
			SHA256              string   `json:"sha256"`
			ApprovedPermissions []string `json:"approved_permissions"`
			UpdateOnly          bool     `json:"update_only,omitempty"`
		}
		decoder := json.NewDecoder(io.LimitReader(r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			problem(w, 400, err)
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			problem(w, 400, errors.New("unexpected additional JSON"))
			return
		}
		catalog, err := catalogService.Cached(r.Context(), pluginCatalogMaxAge)
		if err != nil {
			problem(w, 502, err)
			return
		}
		entry, found := catalog.Find(id)
		if !found {
			problem(w, 404, errors.New("app not in the official catalog"))
			return
		}
		if input.Version != entry.Version || input.SHA256 != entry.SHA256 {
			problem(w, http.StatusConflict, errors.New("catalog changed since confirmation; reload before installing"))
			return
		}
		installed, err := a.installCatalogApp(r.Context(), catalogService, manager, entry, input.ApprovedPermissions, input.UpdateOnly, nil)
		if err != nil {
			problem(w, catalogInstallStatus(err), err)
			return
		}
		jsonResponse(w, http.StatusCreated, installed)
	})
	mux.HandleFunc("GET /api/admin/plugin-apps", func(w http.ResponseWriter, r *http.Request) {
		apps, err := manager.List()
		if err != nil {
			problem(w, 500, err)
			return
		}
		// Apps for an integration tell when it still has to be set up.
		type listed struct {
			pluginapps.App
			NeedsSetup bool `json:"needs_setup,omitempty"`
		}
		list := make([]listed, len(apps))
		for i, app := range apps {
			list[i] = listed{App: app, NeedsSetup: slices.ContainsFunc(app.Permissions, func(p string) bool { return !a.integrationConfigured(p) })}
		}
		jsonResponse(w, 200, map[string]any{"apps": list, "api_version": "1", "runtime": "web", "runtimes": []string{"web", "qtquick-scene"}, "touch_runtime": "QtQuick/QtWebEngine"})
	})
	// Parents see the picture of an app that is switched off or locked for
	// children right now. Nothing but the declared raster cover is served.
	mux.HandleFunc("GET /api/admin/plugin-apps/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		file, err := manager.CoverFile(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, os.ErrNotExist)
			return
		}
		w.Header().Set("Content-Type", mime.TypeByExtension(strings.ToLower(filepath.Ext(file))))
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "private, no-cache")
		http.ServeFile(w, r, file)
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/inspect", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		bytes, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pluginapps.MaxArchiveBytes+1))
		if err != nil {
			problem(w, 400, err)
			return
		}
		if err := pluginapps.CheckHost(bytes, a.Version); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		manifest, err := pluginapps.Inspect(bytes)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, manifest)
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/install", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, pluginapps.MaxArchiveBytes+(2<<20))
		if err := r.ParseMultipartForm(pluginapps.MaxArchiveBytes + 1); err != nil {
			problem(w, 400, err)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("package")
		if err != nil {
			problem(w, 400, err)
			return
		}
		defer file.Close()
		if header.Size > pluginapps.MaxArchiveBytes {
			problem(w, 400, errors.New("package too large"))
			return
		}
		blob, err := io.ReadAll(io.LimitReader(file, pluginapps.MaxArchiveBytes+1))
		if err != nil {
			problem(w, 400, err)
			return
		}
		var approved []string
		if err := json.Unmarshal([]byte(r.FormValue("approved_permissions")), &approved); err != nil {
			problem(w, 400, errors.New("approved_permissions must be a JSON array"))
			return
		}
		// Before anything of an installed version is touched.
		if err := pluginapps.CheckHost(blob, a.Version); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		manifest, err := pluginapps.Inspect(blob)
		if err != nil {
			problem(w, 400, err)
			return
		}
		installed, err := a.installPluginApp(manager, manifest.ID, func() (pluginapps.App, error) {
			return manager.Install(blob, approved, a.pluginInstallOptions())
		})
		if err != nil {
			problem(w, pluginInstallStatus(err), err)
			return
		}
		jsonResponse(w, 201, installed)
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/{id}/presentation", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var settings pluginapps.Presentation
		if err := decode(w, r, &settings); err != nil {
			problem(w, 400, err)
			return
		}
		updated, err := manager.SetSettings(r.PathValue("id"), settings)
		if err != nil {
			problem(w, 400, err)
			return
		}
		// A revoked Gallery opt-in must stop new image requests immediately.
		a.galleryForgetSources()
		jsonResponse(w, 200, updated)
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/{id}/enabled", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		if input.Enabled == nil {
			problem(w, 400, errors.New("enabled is required"))
			return
		}
		if err := a.setPluginAppEnabled(manager, r.PathValue("id"), *input.Enabled); err != nil {
			problem(w, pluginInstallStatus(err), err)
			return
		}
		app, err := manager.Lookup(r.PathValue("id"))
		if err != nil {
			problem(w, 404, err)
			return
		}
		jsonResponse(w, 200, app)
	})
	mux.HandleFunc("DELETE /api/admin/plugin-apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if err := a.revokePluginCameraApproval(r.PathValue("id")); err != nil {
			problem(w, 500, err)
			return
		}
		touchCameraSessions.revokeApp(r.PathValue("id"))
		a.statusBarForget(r.PathValue("id"))
		pluginTouchTokens.revokeApp(r.PathValue("id"))
		if err := webShares.revokeAll(r.PathValue("id")); err != nil {
			problem(w, 500, errors.New("could not revoke the registered browsers"))
			return
		}
		if err := manager.Remove(r.PathValue("id")); err != nil {
			problem(w, 404, err)
			return
		}
		a.integrationsChanged()
		// Again for a browser that was paired while the app was removed.
		if err := webShares.revokeAll(r.PathValue("id")); err != nil {
			log.Printf("CommunityApps: cannot revoke registered browsers: %v", err)
		}
		if err := a.pluginTimers.clearApp(r.PathValue("id")); err != nil {
			problem(w, 500, errors.New("could not persist timer removal"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/{id}/bridge", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		a.handlePluginAppBridge(w, r, manager, r.PathValue("id"))
	})
	mux.HandleFunc("GET /api/plugin-apps/runtime-bridge.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = io.WriteString(w, pluginAppBridgeScript)
	})
	mux.HandleFunc("GET /api/plugin-apps/assets/{id}/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		id, asset := r.PathValue("id"), r.PathValue("asset")
		if asset == "" {
			problem(w, 404, os.ErrNotExist)
			return
		}
		// The app-owned Admin subtree must never be served through the
		// ordinary player asset route, even to an authenticated preview.
		if strings.HasPrefix(asset, "admin/") {
			if app, lookupErr := manager.Lookup(id); lookupErr == nil && app.Admin != nil {
				problem(w, 404, os.ErrNotExist)
				return
			}
		}
		file, err := manager.File(id, asset)
		if err != nil {
			problem(w, 404, err)
			return
		}
		// Only the local touch runner may select the already allowlisted
		// System wallpaper. Remote previews and app-owned backgrounds remain
		// unchanged. A plugin cannot request a different host-origin resource.
		wallpaperPath := ""
		if strings.EqualFold(filepath.Ext(asset), ".html") && touchRequestIsLocal(r) {
			if app, lookupErr := manager.Lookup(id); lookupErr == nil && app.Settings.Background == "system" {
				wallpaperPath, _ = pluginWallpaperForFrame(r.URL.Query().Get("mupi_wallpaper"))
			}
		}
		wallpaperSource, wallpaperStyle := "", ""
		if wallpaperPath != "" {
			wallpaperSource, wallpaperStyle = pluginWallpaperFrameStyle(r.Host, wallpaperPath, r.URL.Query().Get("mupi_adjust"))
		}
		// All untrusted documents receive their own *opaque* browsing context.
		// Never allow same-origin scripting, form submission, parent navigation,
		// service-worker access or Admin requests from the app.
		// Sandboxed iframes have opaque origins: CSP 'self' cannot authorize
		// even their own JS/WASM. Allow ONLY this app's asset directory and
		// the host's fixed, public bridge script; never blanket host API access.
		if !validPluginAssetHost(r.Host) {
			problem(w, http.StatusBadRequest, errors.New("invalid plugin asset host"))
			return
		}
		assetCSP := r.Host + "/api/plugin-apps/assets/" + id + "/"
		bridgeCSP := r.Host + "/api/plugin-apps/runtime-bridge.js"
		imageSources := "img-src " + assetCSP + " data: blob:"
		if wallpaperSource != "" {
			imageSources += " " + wallpaperSource
		}
		w.Header().Set("Content-Security-Policy",
			"sandbox allow-scripts; default-src 'none'; "+
				"script-src "+assetCSP+" "+bridgeCSP+" 'wasm-unsafe-eval'; "+
				"style-src "+assetCSP+" 'unsafe-inline'; "+
				imageSources+"; font-src "+assetCSP+"; media-src "+assetCSP+"; "+
				"connect-src "+assetCSP+"; object-src 'none'; base-uri 'none'; "+
				"form-action 'none'; frame-ancestors 'self'")
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")

		if strings.EqualFold(filepath.Ext(asset), ".html") {
			data, err := os.ReadFile(file)
			if err != nil {
				problem(w, 404, err)
				return
			}
			if len(data) > 4<<20 {
				problem(w, 400, errors.New("HTML too large"))
				return
			}
			// Trusted SDK bridge always runs before application scripts.
			injection := []byte("<script src=\"/api/plugin-apps/runtime-bridge.js\"></script>")
			where := strings.Index(strings.ToLower(string(data)), "<head>")
			if where >= 0 {
				where += len("<head>")
				data = append(append(append([]byte{}, data[:where]...), injection...), data[where:]...)
			}
			if where < 0 {
				data = append(injection, data...)
			}
			if wallpaperStyle != "" {
				// Insert after the app's stylesheet links. A root-only
				// background-image !important keeps the existing solid
				// game board and control styling untouched.
				endHead := strings.Index(strings.ToLower(string(data)), "</head>")
				if endHead >= 0 {
					data = append(append(append([]byte{}, data[:endHead]...), wallpaperStyle...), data[endHead:]...)
				} else {
					data = append([]byte(wallpaperStyle), data...)
				}
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(asset))); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		http.ServeFile(w, r, file)
	})
	mux.HandleFunc("GET /plugin-apps/play", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) || !a.communityAppsEnabled() {
			problem(w, 403, errors.New("Admin login and community apps enabled are required"))
			return
		}
		id := r.URL.Query().Get("id")
		app, err := manager.Lookup(id)
		if err != nil {
			problem(w, 404, err)
			return
		}
		if !app.Enabled {
			problem(w, 403, errors.New("app disabled"))
			return
		}
		if app.Runtime != "web" {
			problem(w, http.StatusUnsupportedMediaType, errors.New("qtquick-scene has no browser preview; launch it on the local touchscreen"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; frame-src 'self'; connect-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'")
		controller := "false"
		effective, grantErr := manager.EffectivePermissions(id)
		if grantErr != nil {
			problem(w, 403, grantErr)
			return
		}
		for _, p := range effective {
			if p == "controller" {
				controller = "true"
			}
		}
		renderPluginHostPage(w, pluginAppHostTemplate, pluginHostPageData{AppID: app.ID, Entry: app.Entry, Controller: controller})
	})
	mux.HandleFunc("GET /plugin-apps/runner.js", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			problem(w, 403, errors.New("Admin login required"))
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, pluginAppRunnerScript)
	})
}

const pluginAppRunnerPage = `<!doctype html><html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1"><title>MuPiBox Community App</title><style>html,body{margin:0;height:100%;background:#101e36;color:white;font-family:system-ui}body{display:flex;flex-direction:column}header{display:flex;justify-content:space-between;align-items:center;padding:7px 14px;font-size:14px}button{background:#4d8cff;color:#fff;border:0;padding:7px 16px;border-radius:8px}iframe{flex:1;border:0;width:100%;min-height:0}#status{font-size:12px;color:#cdd6e0;margin-left:12px}</style></head><body data-app-id="{{.AppID}}" data-entry="{{.Entry}}" data-controller="{{.Controller}}"{{if .Shared}} data-shared="true" data-share-message="{{.SessionRestart}}"{{end}}><header><span>MuPiBox · Community App <span id="status"></span></span>{{if .Shared}}<button id="sound" type="button" hidden>{{.SoundLabel}}</button>{{end}}<button id="close" type="button">Schließen</button></header><iframe id="game" title="Community App" sandbox="allow-scripts"></iframe><script src="{{if .Shared}}/plugin-apps/share-assets/runner.js{{else}}/plugin-apps/runner.js{{end}}"></script></body></html>`

// The iframe does NOT get allow-same-origin. The parent retains the Admin
// cookie; the app never sees it. Only message.source is trusted, not app input.
const pluginAppRunnerScript = `(function(){
"use strict";
const id=document.body.dataset.appId;
const frame=document.querySelector("#game");
const status=document.querySelector("#status");
const touch=document.body.dataset.touch==="true";
const shared=document.body.dataset.shared==="true";
const shareRoute="/plugin-apps/share/"+encodeURIComponent(id);
let token=touch?document.body.dataset.token:"";
let renewal=null;
const restart=touch?document.querySelector("#session-restart"):null;
if(restart)restart.onclick=()=>location.reload();
// Retry only a response explicitly rejected by the server before dispatch.
 // Network errors, denied permissions and revoked sessions are never replayed.
 async function touchFetch(route,options){
  if(!touch)return fetch(route,options);
  const old=token;
  const makeOptions=()=>({...options,headers:{...options.headers,"X-MuPiBox-Touch-Session":token}});
  const response=await fetch(route,makeOptions());
  if(response.status!==403 || !response.headers || response.headers.get("X-MuPiBox-Touch-Renew")!=="1")return response;
  if(token===old){
   if(!renewal)renewal=(async()=>{
    const r=await fetch("/api/plugin-apps/touch/"+encodeURIComponent(id)+"/renew",{
      method:"POST",headers:{"Content-Type":"application/json","X-MuPiBox-Touch-Session":old},body:"{}"});
    if(!r.ok)throw Error("touch session renewal failed");
    const data=await r.json();
    if(typeof data.token!=="string"||!(/^[a-f0-9]{64}$/).test(data.token))throw Error("invalid renewal token");
    token=data.token; cameraActive=false;cameraDevice="";
    if(cameraLive)cameraLive.hidden=true;
   })().finally(()=>{renewal=null});
   try{await renewal}catch(_e){return response}
  }
  return fetch(route,makeOptions());
 }
const cameraPreapproved=touch&&document.body.dataset.cameraAuto==="true";
// Paint the chosen QtQuick wallpaper inside Chromium itself. QtWebEngine on
// Raspberry Pi can show black instead of compositing a transparent WebEngineView
// over the native QML scene. The CSS copy works with sandboxed transparent apps.
// Accept only exact same-origin background routes; never allow arbitrary URLs.
if(touch&&document.body.dataset.background==="system"){
 const requested=new URLSearchParams(location.search).get("wallpaper");
 const adjustment=Number(new URLSearchParams(location.search).get("adjust")||0);
 const backdrop=document.querySelector("#theme-wallpaper");
 if(requested&&backdrop){
  try{
   const url=new URL(requested,location.origin);
   if(url.origin===location.origin&&
      /^\/api\/background\/(?:theme\/[a-z0-9-]+\.(?:png|jpe?g)|custom|gallery-[a-z0-9-]+)$/.test(url.pathname)){
    backdrop.hidden=false;
    backdrop.style.backgroundImage="url("+JSON.stringify(url.pathname+url.search)+")";
    // The child iframe has a separately composited dark canvas on Chromium.
    // Pass the same vetted path to the host's HTML/CSP injection so the
    // background is drawn inside its root, behind the app's transparent CSS.
    frame.dataset.systemWallpaper=url.pathname+url.search;
    frame.dataset.systemAdjustment=String(Number.isFinite(adjustment)?Math.max(-80,Math.min(80,adjustment)):0);
    if(Number.isFinite(adjustment)&&adjustment!==0){
     const alpha=Math.min(0.8,Math.abs(adjustment)/100);
     backdrop.style.boxShadow="inset 0 0 0 100vmax "+(adjustment<0?"rgba(0,0,0,":"rgba(255,255,255,")+alpha+")";
    }
   }
  }catch(_e){}
 }
}

document.querySelector("#close").onclick=()=>{
 if(touch){location.href="/plugin-apps/touch-exit";return}
 if(shared){
  frame.remove();
  void fetch(shareRoute+"/close",{method:"POST",keepalive:true})
   .catch(()=>{}).finally(()=>location.replace("about:blank"));
  return;
 }
 window.close();if(!window.closed)location.href="/admin/"
};
let ready=false;
let inFlight=0;
let cameraActive=false,cameraDevice="",cameraPending=false;
const cameraLive=document.querySelector("#camera-live");
const cameraDialog=document.querySelector("#camera-consent");
function askCameraConsent(){
 if(!touch||!cameraDialog)return Promise.resolve(false);
 return new Promise(resolve=>{
  cameraDialog.hidden=false;
  let done=false;
  const accept=document.querySelector("#camera-allow"),deny=document.querySelector("#camera-deny");
  const finish=allowed=>{
   if(done)return;
   done=true;cameraDialog.hidden=true;
   accept.onclick=null;deny.onclick=null;
   resolve(allowed);
  };
  accept.onclick=()=>finish(true);
  deny.onclick=()=>finish(false);
 });
}
async function cameraRequest(method,payload){
 if(!touch)throw Error("Camera only available on the local MuPiBox touchscreen");
 if(method==="camera.start"){
  if(cameraPending)throw Error("camera confirmation already pending");
  if(!payload||typeof payload.id!=="string")throw Error("invalid camera ID");
  if(!cameraActive||cameraDevice!==payload.id){
   cameraPending=true;
   let approved=false;
   try{approved=cameraPreapproved||await askCameraConsent()}finally{cameraPending=false}
   if(!approved)throw Error("camera permission denied by user");
  }
  method="camera.enable";
  payload={id:payload.id,parental_approved:cameraPreapproved,...(payload.preview===undefined?{}:{preview:payload.preview}),...(payload.fps===undefined?{}:{fps:payload.fps})};
 }else if(method==="camera.preview"){
  if(!cameraActive)throw Error("camera is not enabled");
 }else if(method==="camera.capture"){
  if(!cameraActive)throw Error("camera is not enabled");
  method="camera.frame";
 }else if(method==="camera.stop"){
  method="camera.disable";
 }
 const response=await fetch("/api/plugin-apps/touch/"+encodeURIComponent(id)+"/bridge",{
  method:"POST",headers:{"Content-Type":"application/json","X-MuPiBox-Touch-Session":token},
  body:JSON.stringify({method,payload})
 });
 const result=await response.json();
 if(!response.ok)throw Error(result.error||"camera HTTP "+response.status);
 if(method==="camera.enable"){
  cameraActive=true;cameraDevice=payload.id;
  if(cameraLive)cameraLive.hidden=false;
 }
 if(method==="camera.disable"){
  cameraActive=false;cameraDevice="";
  if(cameraLive)cameraLive.hidden=true;
 }
 return result;
}
if(cameraLive)cameraLive.onclick=()=>{
 void cameraRequest("camera.stop",{}).catch(console.warn);
 emit("camera.stopped",{});
};
async function sharedRequest(payload){
 if(!touch&&!shared)throw Error("Shared files are available only on the MuPiBox touchscreen or an authorized paired browser");
 const target=payload&&payload.path;
 if(typeof target!=="string"||target.length<1||target.length>240||
    target.split("/").some(part=>!part||part[0]==="."||part.includes("\\")||part.includes(":")))
  throw Error("invalid shared file path");
 const url=(shared?shareRoute:"/api/plugin-apps/touch/"+encodeURIComponent(id))+"/shared/"+
   target.split("/").map(encodeURIComponent).join("/");
 const response=await touchFetch(url,{method:"GET",cache:"no-store",
   headers:shared?{"X-MuPiBox-Shared-Read":"1"}:{"X-MuPiBox-Touch-Session":token}});
 if(!response.ok)throw Error("shared file HTTP "+response.status);
 return {blob:await response.blob()};
}
// A paired browser plays the app's own recordings and its speech itself. The
// box approves the title or speaks the text and hands out the file; its own
// playback is not touched. One sound at a time, and it ends with the page.
const soundButton=document.querySelector("#sound");
let recordingAudio=null,recordingRun=null;
function endRecording(run,state){
 if(!run||run.done)return false;
 run.done=true;run.state=state;
 if(run.request)run.request.abort();
 if(run.url)URL.revokeObjectURL(run.url);
 if(recordingRun===run&&recordingAudio){recordingAudio.onended=recordingAudio.onerror=null;recordingAudio.pause();recordingAudio.removeAttribute("src")}
 if(soundButton)soundButton.hidden=true;
 for(const wake of run.waiting.splice(0))wake();
 return true;
}
async function speechFile(payload,signal){
 const response=await fetch(shareRoute+"/speech",{method:"POST",signal,headers:{"Content-Type":"application/json"},
  body:JSON.stringify({text:payload&&payload.text})});
 if(!response.ok)throw Error((await response.json().catch(()=>({}))).error||"speech HTTP "+response.status);
 return {blob:await response.blob()};
}
async function startRecording(payload,kind="recording"){
 endRecording(recordingRun,"stopped");
 const run={kind,request:new AbortController(),id:Array.from(crypto.getRandomValues(new Uint8Array(12)),b=>b.toString(16).padStart(2,"0")).join(""),state:"playing",done:false,url:"",waiting:[]};
 recordingRun=run;
 try{
  const {blob}=await (kind==="tts"?speechFile(payload,run.request.signal):sharedRequest(payload));
  if(run.done)throw Error("recording was stopped");
  run.url=URL.createObjectURL(blob);
  recordingAudio=recordingAudio||new Audio();
  recordingAudio.onended=()=>endRecording(run,"completed");
  recordingAudio.onerror=()=>endRecording(run,"error");
  recordingAudio.src=run.url;
  try{await recordingAudio.play()}catch(error){
   if(run.done)throw Error(run.state==="error"?"recording could not be played":"recording was stopped");
   // Browsers want a touch before the first sound of a page.
   if(!error||error.name!=="NotAllowedError"||!soundButton)throw Error("recording could not be played");
   soundButton.hidden=false;
   soundButton.onclick=()=>{soundButton.hidden=true;recordingAudio.play().catch(()=>endRecording(run,"error"))};
  }
  return {playing:true,request_id:run.id};
 }catch(error){
  if(!endRecording(run,"error")&&run.state==="stopped")throw Error("recording was stopped");
  throw error;
 }
}
async function recordingRequest(method,payload,kind="recording"){
 const run=recordingRun&&recordingRun.kind===kind?recordingRun:null,wanted=payload&&payload.request_id;
 if(method.endsWith(".stop")){
  const mine=!!run&&(!wanted||wanted===run.id);
  return {ok:true,stopped:mine&&endRecording(run,"stopped")};
 }
 if(method.endsWith(".wait")){
  if(!run||run.id!==wanted)return {state:"stopped",done:true,request_id:wanted};
  if(!run.done)await new Promise(resolve=>{run.waiting.push(resolve);setTimeout(resolve,15000)});
  return {state:run.state,done:run.done,request_id:run.id};
 }
 return {state:run?run.state:"idle",playing:!!run&&!run.done,request_id:run?run.id:""};
}
async function photoAlbumRequest(method,payload){
 if(!touch)throw Error("Photo album is available only on the local touchscreen");
 const response=await fetch("/api/plugin-apps/touch/"+encodeURIComponent(id)+"/gallery",{
  method:"POST",headers:{"Content-Type":"application/json","X-MuPiBox-Touch-Session":token},
  body:JSON.stringify({method,payload:payload||{}})
 });
 if(!response.ok){const p=await response.json().catch(()=>({}));throw Error(p.error||"album HTTP "+response.status)}
 if(method==="photos.album.get")return {blob:await response.blob()};
 return response.json();
}
async function photoRequest(method,payload){
 if(!touch)throw Error("Photos are available only on the MuPiBox touchscreen");
 const base="/api/plugin-apps/touch/"+encodeURIComponent(id)+"/photos";
 const headers={"X-MuPiBox-Touch-Session":token};
 let url=base,options={method:"GET",headers};
 if(method==="photos.save"){
  const blob=payload&&payload.blob;
  if(!(blob instanceof Blob)||!["image/png","image/jpeg"].includes(blob.type)||blob.size<1||blob.size>8*1024*1024)
   throw Error("A PNG or JPEG Blob (maximum 8 MiB) is required");
  options={method:"POST",headers:{...headers,"Content-Type":blob.type},body:blob};
 }else if(method==="photos.get"||method==="photos.delete"){
  const photo=payload&&payload.id;
  if(typeof photo!=="string"||!/^\d{8}T\d{6}\.\d{9}Z-[a-f0-9]{16}\.(png|jpg)$/.test(photo))throw Error("invalid photo ID");
  url+="/"+encodeURIComponent(photo);
  if(method==="photos.delete")options.method="DELETE";
 }else if(method!=="photos.list")throw Error("unsupported photo operation");
 const bucket=payload&&payload.bucket;
 if(bucket!==undefined){
  if(!["photos","originals","edited"].includes(bucket))throw Error("invalid photo bucket");
  url+="?bucket="+encodeURIComponent(bucket);
 }
 const response=await touchFetch(url,options);
 if(!response.ok){
  const problem=await response.json().catch(()=>({}));
  throw Error(problem.error||"photo HTTP "+response.status);
 }
 if(method==="photos.get")return {blob:await response.blob()};
 return response.json();
}

const emit=(event,payload)=>{if(ready)frame.contentWindow.postMessage({kind:"mupi.event",event,payload},"*")};
if(touch)window.addEventListener("mupi-timer-due",e=>{
 const slot=Number(e.detail);
 if(Number.isInteger(slot)&&slot>=1&&slot<=2)emit("timer.fired",{slot});
});
window.addEventListener("message",async(e)=>{
 if(e.source!==frame.contentWindow || !e.data || e.data.kind!=="mupi.invoke")return;
 const {seq,method,payload}=e.data;
if(!Number.isSafeInteger(seq)||seq<0||seq>2147483647||!["host.context","host.capabilities","app.status","device.info","device.system","device.display","device.audio","device.metrics","library.folders","library.tracks","library.play","playback.status","playback.queue","playback.transport","playback.control","playback.seek","playback.volume","playback.select","optical.list","optical.disc","optical.play","optical.status","optical.transport","optical.seek","optical.metadata","optical.drive","storage.get","storage.set","config.get","timer.set","timer.list","timer.cancel","statusbar.set","statusbar.clear","audio.note","audio.chord","audio.clip","audio.sample.prepare", "audio.sample.play","audio.sample.stop","audio.sample.volume","audio.music.prepare","audio.music.pause","audio.music.resume","audio.music.hold","audio.music.restore","audio.music.play","audio.music.stop","audio.music.volume","camera.list","camera.modes","camera.start","camera.preview","camera.capture","camera.stop","photos.save","photos.list","photos.get","photos.delete","photos.album.list","photos.album.page","photos.album.get","photos.album.import","shared.list","shared.read","covers.sample","coloring.list","coloring.get","audio.recording.play","audio.recording.stop","audio.recording.wait","audio.recording.status","tts.status","tts.speak","tts.stop","tts.wait","tts.prepare","links.list","links.open","homeassistant.list","homeassistant.command","wled.list","wled.command","audiobookshelf.books","audiobookshelf.cover","audiobookshelf.play","tidal.tiles","tidal.browse","tidal.cover","tidal.play","weather.forecast","football.data","app.exit"].includes(method))return;
 if(inFlight>=16)return;
 inFlight++;
 try{
  if(method==="app.exit"){frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:{}}, "*");document.querySelector("#close").click();return}
  if(method.startsWith("camera.")){
   const result=await cameraRequest(method,payload);
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:result},"*");
   return;
  }
  if(method==="shared.read"){
   const result=await sharedRequest(payload);
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:result},"*");
   return;
  }
  if(shared&&method.startsWith("audio.recording.")&&method!=="audio.recording.play"){
   const result=await recordingRequest(method,payload);
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:result},"*");
   return;
  }
  if(shared&&method==="tts.speak"){
   const started=await startRecording(payload,"tts");
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:{speaking:true,request_id:started.request_id,after_clip_queued:false}},"*");
   return;
  }
  if(shared&&(method==="tts.stop"||method==="tts.wait")){
   const result=await recordingRequest(method,payload,"tts");
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:result},"*");
   return;
  }
  if(method.startsWith("photos.")){
   const result=await (method.startsWith("photos.album.")?photoAlbumRequest(method,payload):photoRequest(method,payload));
   frame.contentWindow.postMessage({kind:"mupi.reply",seq,data:result},"*");
   return;
  }
  const route=shared?shareRoute+"/bridge":touch?"/api/plugin-apps/touch/"+encodeURIComponent(id)+"/bridge":"/api/admin/plugin-apps/"+encodeURIComponent(id)+"/bridge";
  const headers={"Content-Type":"application/json"};
  if(touch)headers["X-MuPiBox-Touch-Session"]=token;
  const response=await touchFetch(route,{
    method:"POST",headers,
    body:JSON.stringify({method,payload})
  });
  let data=await response.json();
  if(!response.ok){
   if(shared&&response.status===403&&data.error==="community app session expired or revoked"){
    status.textContent=document.body.dataset.shareMessage;
    status.setAttribute("role","status");
   }
   if(restart&&restart.hidden&&response.status===403&&data.error==="invalid or expired touch session"){
    restart.hidden=false;
    restart.focus();
   }
   const error=Error(data.error||"HTTP "+response.status);
   if(method.startsWith("library."))error.status=response.status;
   throw error;
  }
  if(shared&&method==="audio.recording.play")data=await startRecording(payload);
  if(shared&&method==="tts.status"){
   const own=await recordingRequest(method,payload,"tts");
   data={...data,state:own.state,speaking:own.playing,request_id:own.request_id,preRenderingEnabled:false};
  }
  frame.contentWindow.postMessage({kind:"mupi.reply",seq,data},"*");
 }catch(error){frame.contentWindow.postMessage({kind:"mupi.reply",seq,error:String(error.message||error),status:error.status},"*")}
 finally{inFlight=Math.max(0,inFlight-1)}
});
frame.addEventListener("load",()=>{ready=true;status.textContent="";emit("lifecycle.resume",{})});
window.addEventListener("pagehide",()=>{
 emit("lifecycle.pause",{});
 endRecording(recordingRun,"stopped");
 // A remote Admin preview also owns audio; it must stop on navigation.
 if(!touch&&!shared)void fetch("/api/admin/plugin-apps/"+encodeURIComponent(id)+"/bridge",{
   method:"POST",headers:{"Content-Type":"application/json"},keepalive:true,
   body:JSON.stringify({method:"tts.stop",payload:{}})
 }).catch(()=>{});
 if(!touch&&!shared)void fetch("/api/admin/plugin-apps/"+encodeURIComponent(id)+"/bridge",{
   method:"POST",headers:{"Content-Type":"application/json"},keepalive:true,
   body:JSON.stringify({method:"audio.sample.stop",payload:{}})
 }).catch(()=>{});
 cameraActive=false;
 touch && void cameraRequest("camera.stop",{}).catch(()=>{});
 if(touch)void fetch("/api/plugin-apps/touch/"+encodeURIComponent(id)+"/exit",{
   method:"POST",headers:{"X-MuPiBox-Touch-Session":token},keepalive:true
 }).catch(()=>{});
});
document.addEventListener("visibilitychange",()=>{
 emit(document.hidden?"lifecycle.pause":"lifecycle.resume",{});
 if(document.hidden && touch && cameraActive){
  void cameraRequest("camera.stop",{}).catch(()=>{});
  emit("camera.stopped",{});
 }
});
const frameAssetURL="/api/plugin-apps/assets/"+encodeURIComponent(id)+"/"+document.body.dataset.entry.split("/").map(encodeURIComponent).join("/");
frame.src=frameAssetURL+(touch&&frame.dataset.systemWallpaper
  ? "?mupi_wallpaper="+encodeURIComponent(frame.dataset.systemWallpaper)
    +"&mupi_adjust="+encodeURIComponent(frame.dataset.systemAdjustment||"0")
  : "");
window.addEventListener("keydown",(e)=>{
 const map={ArrowUp:"UP",ArrowDown:"DOWN",ArrowLeft:"LEFT",ArrowRight:"RIGHT",Enter:"A"," ":"A",Escape:"BACK"};
 if(map[e.key]){emit("input",{button:map[e.key],action:"press"});e.preventDefault()}
});
// Gamepad HID snapshots are strictly loopback-only. The browser page cannot
// read the device itself, so the trusted host forwards only button edges.
// A remote admin preview does not poll HID (and cannot bypass that rule).
if(touch && document.body.dataset.controller==="true" && ["127.0.0.1","localhost"].includes(location.hostname)){
 let previous={};
 let initialized=false,previousConnected=false;
 let disconnected=false,pollBusy=false,lastDisconnectedProbe=0;
 // Keep B as the historical right-shoulder alias for existing apps.
 // Additional physical keys enable a game to bind music to the face B
 // button and sprint to the shoulder without changing existing plugins.
 const mapping={up:["UP"],down:["DOWN"],left:["LEFT"],right:["RIGHT"],
   jump:["A"],sprint:["B","SPRINT"],music:["MUSIC"],mute:["MUTE"],start:["START"]};
 setInterval(async()=>{
  if(disconnected || document.hidden || !ready || pollBusy)return;
  // The native game's latency budget is 25ms with a connected pad.
  // Unconnected devices are probed only every 400ms.
  if(!previousConnected && Date.now()-lastDisconnectedProbe<400)return;
  lastDisconnectedProbe=Date.now();
  pollBusy=true;
  try{
   const route="/api/plugin-apps/touch/"+encodeURIComponent(id)+"/controller";
   const response=await fetch(route,{cache:"no-store",headers:{"X-MuPiBox-Touch-Session":token}});
   if(!response.ok){if(response.status===403)disconnected=true;return}
   const now=await response.json();
   const connected=!!now.connected;
   // A newly connected pad takes a fresh baseline; pre-held controls
   // cannot trigger a phantom jump or exit after reconnecting.
   if(!initialized||(connected&&!previousConnected)){
    for(const physical of Object.keys(mapping)) previous[physical]=!!(connected&&now[physical]);
    initialized=true;
    previousConnected=connected;
    emit("controller.connection",{connected,bluetooth:!!now.bluetooth});
    return;
   }
   if(connected!==previousConnected)
    emit("controller.connection",{connected,bluetooth:!!now.bluetooth});
   for(const [physical,buttons] of Object.entries(mapping)){
    const pressed=!!(connected&&now[physical]);
    if(pressed!==!!previous[physical]){
     for(const button of buttons)
      emit("input",{button,action:pressed?"press":"release"});
    }
    previous[physical]=pressed;
   }
   previousConnected=connected;
  }catch(_e){}finally{pollBusy=false}
 },25);
}
})();
`

const pluginAppBridgeScript = `(function(){
"use strict";
const pending=new Map(),handlers=new Set();let seq=0;
window.__MUPIBOX_BRIDGE__={
 invoke:function(method,payload){
  return new Promise((resolve,reject)=>{
   if(pending.size>32)return reject(Error("too many bridge requests"));
   const id=++seq;pending.set(id,{resolve,reject});
   window.parent.postMessage({kind:"mupi.invoke",seq:id,method,payload},"*");
   setTimeout(()=>{if(pending.has(id)){pending.delete(id);reject(Error("bridge timeout"))}},method==="tts.speak"?50000:(method==="tts.wait"||method==="audio.recording.wait"?20000:(method.startsWith("photos.")?30000:8000)));
  });
 },
 subscribe:function(fn){handlers.add(fn);return()=>handlers.delete(fn)}
};
const keys={ArrowUp:"UP",ArrowDown:"DOWN",ArrowLeft:"LEFT",ArrowRight:"RIGHT",Enter:"A"," ":"A",Escape:"BACK",Backspace:"BACK"};
window.addEventListener("keydown",(e)=>{const button=keys[e.key];if(!button)return;e.preventDefault();for(const fn of handlers){try{fn({event:"input",payload:{button,action:"press"}})}catch(_e){}}});
window.addEventListener("message",(e)=>{
 if(e.source!==window.parent||!e.data)return;
 const msg=e.data;
 if(msg.kind==="mupi.reply"){const p=pending.get(msg.seq);if(!p)return;pending.delete(msg.seq);if(msg.error){const error=Error(msg.error);if(Number.isInteger(msg.status))error.status=msg.status;p.reject(error)}else p.resolve(msg.data)}
 if(msg.kind==="mupi.event"&&typeof msg.event==="string"){
  for(const fn of handlers){try{fn({event:msg.event,payload:msg.payload||{}})}catch(_e){}}
 }
});
})();
`

// The trusted host wrappers use contextual HTML escaping. Third-party app
// documents themselves remain confined to the existing opaque-origin iframe.
type pluginHostPageData struct {
	AppID, AppName, Entry, Controller, Background, CameraAuto, TouchToken, AssetLease string
	SessionRestart, SoundLabel                                                        string
	Shared                                                                            bool
}

var (
	pluginAppHostTemplate   = template.Must(template.New("play").Parse(pluginAppRunnerPage))
	pluginTouchHostTemplate = template.Must(template.New("touch").Parse(pluginTouchRunnerPage))
	pluginAdminHostTemplate = template.Must(template.New("admin").Parse(pluginAdminPage))
)

func renderPluginHostPage(w http.ResponseWriter, page *template.Template, data pluginHostPageData) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if err := page.Execute(w, data); err != nil {
		log.Printf("plugin host render failed: %v", err)
	}
}
