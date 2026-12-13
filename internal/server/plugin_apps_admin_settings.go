package server

// Admin-owned per-app configuration. This does NOT add methods to the
// untrusted community SDK or grant file access to a game.
import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"mupibox/internal/pluginapps"
)

type pluginAdminSettingsUpdate struct {
	Value            json.RawMessage `json:"value"`
	ExpectedRevision string          `json:"expectedRevision"`
}

func (a *API) registerPluginAdminSettingsRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) {
			problem(w, http.StatusUnauthorized, errors.New("authenticated Admin session required"))
			return false
		}
		if !a.communityAppsEnabled() {
			problem(w, http.StatusForbidden, errors.New("community apps are disabled"))
			return false
		}
		if r.Method != http.MethodGet && !sameOriginBrowserTerminal(r) {
			problem(w, http.StatusForbidden, errors.New("same-origin Admin request required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/plugin-apps/{id}/admin-settings", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		value, revision, err := manager.AppAdminSettingsGet(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"value": value, "revision": revision})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/{id}/admin-settings", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, pluginapps.MaxAppAdminSettingsBytes+1024)
		if r.Header.Get("Content-Type") != "application/json" {
			problem(w, http.StatusUnsupportedMediaType, errors.New("application/json required"))
			return
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var incoming pluginAdminSettingsUpdate
		if err := dec.Decode(&incoming); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if dec.Decode(new(any)) != io.EOF {
			problem(w, http.StatusBadRequest, errors.New("trailing JSON"))
			return
		}
		revision, err := manager.AppAdminSettingsSet(r.PathValue("id"), incoming.Value, incoming.ExpectedRevision)
		if errors.Is(err, pluginapps.ErrAppAdminSettingsRevision) {
			problem(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"revision": revision})
	})
}
