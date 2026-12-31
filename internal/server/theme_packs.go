package server

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"mupibox/internal/store"
	"mupibox/internal/themepacks"
)

const defaultCommunityThemesDir = "/var/lib/mupibox-ng/themes"

var themeManagers sync.Map

// Overridden only in isolated catalog tests.
var newCommunityThemeCatalogService = themepacks.NewCatalogService

func themePackManager() *themepacks.Manager {
	root := strings.TrimSpace(os.Getenv("MUPIBOX_THEMES_DIR"))
	if root == "" {
		root = defaultCommunityThemesDir
	}
	if x, ok := themeManagers.Load(root); ok {
		return x.(*themepacks.Manager)
	}
	x, _ := themeManagers.LoadOrStore(root, &themepacks.Manager{Root: root})
	return x.(*themepacks.Manager)
}

func (a *API) removeThemeNightRule(id string) error {
	settings, err := a.currentSettings()
	if err != nil {
		return err
	}
	rules := maps.Clone(settings.ThemeNightOverrides)
	delete(rules, id)
	settings.ThemeNightOverrides = rules
	return a.Store.SaveBoxSettings(settings)
}

func (a *API) registerCommunityThemeRoutes(mux *http.ServeMux) {
	manager := themePackManager()
	catalogService := newCommunityThemeCatalogService()
	a.registerThemePictureRoute(mux, catalogService)
	mux.HandleFunc("GET /api/admin/themes/catalog", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		catalog, err := catalogService.Fetch(r.Context())
		if err != nil {
			problem(w, 502, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, catalog)
	})
	mux.HandleFunc("POST /api/admin/themes/catalog/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		var request struct {
			Version string `json:"version"`
			SHA256  string `json:"sha256"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		catalog, err := catalogService.Fetch(r.Context())
		if err != nil {
			problem(w, 502, err)
			return
		}
		entry, ok := catalog.Find(id)
		if !ok {
			problem(w, 404, errors.New("theme missing from official catalog"))
			return
		}
		if request.Version != entry.Version || request.SHA256 != entry.SHA256 {
			problem(w, 409, errors.New("theme catalog changed; refresh before installing"))
			return
		}
		if installed, lookupErr := manager.Lookup(id); lookupErr == nil {
			if themepacks.CompareVersions(installed.Version, entry.Version) > 0 {
				problem(w, 409, errors.New("refusing to downgrade an installed theme from the official catalog"))
				return
			}
		} else if !os.IsNotExist(lookupErr) {
			problem(w, 500, lookupErr)
			return
		}
		blob, err := catalogService.Download(r.Context(), entry)
		if err != nil {
			problem(w, 502, err)
			return
		}
		p, err := manager.Install(blob)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, http.StatusCreated, p)
	})
	mux.HandleFunc("GET /api/admin/themes", func(w http.ResponseWriter, r *http.Request) {
		list, err := manager.List()
		if err != nil {
			problem(w, 500, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"api_version": "1", "themes": list})
	})
	mux.HandleFunc("POST /api/admin/themes/designer/import", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, themepacks.MaxArchiveBytes)
		blob, err := io.ReadAll(r.Body)
		if err != nil {
			problem(w, 400, err)
			return
		}
		draft, err := themepacks.ImportDesignerTheme(blob)
		if err != nil {
			problem(w, 400, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		jsonResponse(w, 200, draft)
	})
	mux.HandleFunc("POST /api/admin/themes/designer/export", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var request themepacks.DesignerExportRequest
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		archive, err := themepacks.ExportDesignerTheme(request)
		if err != nil {
			problem(w, 400, err)
			return
		}
		themepacks.DesignerPackageHeaders(w, request.ID)
		w.WriteHeader(200)
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("POST /api/admin/themes/custom/export", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var request struct {
			ID     string                    `json:"id"`
			Name   string                    `json:"name"`
			Custom store.CustomThemeSettings `json:"custom_theme"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		data, err := themepacks.ExportCustomTheme(request.ID, request.Name, request.Custom)
		if err != nil {
			problem(w, 400, err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.mupitheme"`, strings.TrimSpace(request.ID)))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/admin/themes/inspect", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		blob, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themepacks.MaxArchiveBytes+1))
		if err != nil {
			problem(w, 400, err)
			return
		}
		p, err := themepacks.Inspect(blob)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, p)
	})
	mux.HandleFunc("POST /api/admin/themes/install", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, themepacks.MaxArchiveBytes+(2<<20))
		if err := r.ParseMultipartForm(themepacks.MaxArchiveBytes); err != nil {
			problem(w, 400, err)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, _, err := r.FormFile("package")
		if err != nil {
			problem(w, 400, err)
			return
		}
		defer file.Close()
		blob, err := io.ReadAll(io.LimitReader(file, themepacks.MaxArchiveBytes+1))
		if err != nil {
			problem(w, 400, err)
			return
		}
		p, err := manager.Install(blob)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, http.StatusCreated, p)
	})
	mux.HandleFunc("DELETE /api/admin/themes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 503, err)
			return
		}
		if settings.Theme == id {
			problem(w, http.StatusConflict, fmt.Errorf("switch to another theme before removing the active theme"))
			return
		}
		for owner, rule := range settings.ThemeNightOverrides {
			if owner != id && (rule.DayTheme == id || rule.NightTheme == id) {
				problem(w, http.StatusConflict, fmt.Errorf("remove the theme from day/night assignments before uninstalling"))
				return
			}
		}
		if err := manager.Remove(id); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				problem(w, 404, err)
			} else {
				problem(w, 400, err)
			}
			return
		}
		// The rule of a removed theme cannot be reached in the admin any more,
		// but would keep its day and night themes from being uninstalled.
		if _, ok := settings.ThemeNightOverrides[id]; ok && a.Store != nil {
			if err := a.removeThemeNightRule(id); err != nil {
				problem(w, 500, err)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/themes/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := manager.Lookup(r.PathValue("id"))
		if err != nil {
			problem(w, 404, errors.New("theme not found"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, p)
	})
	mux.HandleFunc("GET /api/themes/{id}/assets/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		asset := r.PathValue("asset")
		f, info, err := manager.OpenAsset(r.PathValue("id"), asset)
		if err != nil {
			problem(w, 404, errors.New("theme asset not found"))
			return
		}
		defer f.Close()
		// ServeContent knows the MIME type; all served files are specifically
		// declared data assets. No SVG, HTML, JS or QML is ever served here.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=120")
		if strings.EqualFold(filepath.Ext(asset), ".ttf") || strings.EqualFold(filepath.Ext(asset), ".otf") {
			w.Header().Set("Content-Type", "font/ttf")
		}
		http.ServeContent(w, r, filepath.Base(asset), info.ModTime(), f)
	})
}
