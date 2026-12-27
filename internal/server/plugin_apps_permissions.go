package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"mupibox/internal/core"
	"mupibox/internal/pluginapps"
)

func (a *API) registerPluginAppGrantRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) || !a.communityAppsEnabled() {
			problem(w, 403, errors.New("authenticated admin required"))
			return false
		}
		if r.Method != http.MethodGet && !sameOriginBrowserTerminal(r) {
			problem(w, 403, errors.New("same-origin required"))
			return false
		}
		w.Header().Set("Cache-Control", "no-store")
		return true
	}
	mux.HandleFunc("GET /api/admin/plugin-apps/{id}/permissions", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		grants, err := manager.AppPermissionGrantsGet(r.PathValue("id"))
		if err != nil {
			problem(w, 403, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"permissions": grants})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/{id}/permissions", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		var input struct {
			Permission string `json:"permission"`
			Enabled    *bool  `json:"enabled"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Enabled == nil {
			problem(w, 400, errors.New("permission and enabled required"))
			return
		}
		if !*input.Enabled && input.Permission == "camera" {
			if err := a.revokePluginCameraApproval(r.PathValue("id")); err != nil {
				problem(w, 500, err)
				return
			}
		}
		if input.Permission == "timers" {
			if err := a.pluginTimers.clearApp(r.PathValue("id")); err != nil {
				problem(w, 500, errors.New("could not persist timer removal"))
				return
			}
		}
		grants, err := manager.AppPermissionGrantsSet(r.PathValue("id"), input.Permission, *input.Enabled)
		if err != nil {
			problem(w, 403, err)
			return
		}
		// Revoking the capability must also stop an already running disc.
		// The CD is a single physical resource, so stopping it is safer
		// than leaving playback controlled by a no-longer-authorized app.
		if input.Permission == "optical-media" && !*input.Enabled && a.Player != nil {
			_ = a.Player.Execute(core.Command{Action: "optical_stop"})
		}
		a.integrationsChanged()
		// Revoke cached touch grants so a previously authorised local
		// session cannot retain an old capability snapshot.
		pluginTouchTokens.revokeApp(r.PathValue("id"))
		touchCameraSessions.revokeApp(r.PathValue("id"))

		jsonResponse(w, 200, map[string]any{"permissions": grants})
	})
}
