package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

func (a *API) registerPluginAutostartRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) || (r.Method != "GET" && !sameOriginBrowserTerminal(r)) {
			problem(w, 403, errors.New("authenticated same-origin Admin required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/plugin-apps/autostart", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		id, err := manager.Autostart()
		if err != nil {
			problem(w, 500, errors.New("autostart setting unavailable"))
			return
		}
		jsonResponse(w, 200, map[string]string{"app_id": id})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/autostart", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		var in struct {
			AppID *string `json:"app_id"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || in.AppID == nil || d.Decode(new(any)) != io.EOF {
			problem(w, 400, errors.New("app_id required"))
			return
		}
		if err := manager.SetAutostart(*in.AppID); err != nil {
			problem(w, 400, errors.New("select an installed, enabled app"))
			return
		}
		jsonResponse(w, 200, map[string]string{"app_id": *in.AppID})
	})
	// Independent of /api/home, catalog, and remote providers. This only
	// resolves metadata; the normal touch renderer still checks all grants.
	mux.HandleFunc("GET /api/plugin-apps/touch/autostart", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !touchRequestIsLocal(r) {
			problem(w, 403, errors.New("touch plugin API is local-only"))
			return
		}
		none := func() { jsonResponse(w, 200, map[string]any{"app": nil}) }
		if !a.communityAppsEnabled() || a.parentalPlaybackAllowed("games") != nil {
			none()
			return
		}
		id, err := manager.Autostart()
		if err != nil || id == "" || a.parentalGameAllowed(id) != nil {
			none()
			return
		}
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled || (app.Runtime == pluginapps.NotesRuntime && !qtguest.Available()) || (app.Runtime == "web" && !pluginWebEngineAvailable()) {
			none()
			return
		}
		if _, err = manager.File(id, app.Entry); err != nil && app.Runtime != pluginapps.NotesRuntime {
			none()
			return
		}
		jsonResponse(w, 200, map[string]any{"app": map[string]any{"id": app.ID, "name": app.Name, "version": app.Version, "entry": app.Entry, "runtime": touchRuntime(app), "category": app.Settings.Category, "presentation": app.Settings, "display": app.Display, "icon": app.Icon, "cover": app.Cover}})
	})
}
