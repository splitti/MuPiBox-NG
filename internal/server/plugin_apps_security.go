package server

import (
	"encoding/json"
	"errors"
	"io"
	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
	"net/http"
)

// The Security tab is an authenticated, read-only activity and per-app
// approval overview. User-supplied QML is still NOT installable through the
// ordinary catalog. A policy approval never changes the runtime allowlist.
func (a *API) registerPluginAppSecurityRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) {
			problem(w, http.StatusForbidden, errors.New("admin required"))
			return false
		}
		if r.Method != http.MethodGet && !sameOriginBrowserTerminal(r) {
			problem(w, http.StatusForbidden, errors.New("same-origin required"))
			return false
		}
		w.Header().Set("Cache-Control", "no-store")
		return true
	}
	mux.HandleFunc("GET /api/admin/plugin-apps/security", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		apps, err := manager.List()
		if err != nil {
			problem(w, 500, err)
			return
		}
		type appInfo struct {
			ID         string              `json:"id"`
			Name       string              `json:"name"`
			Version    string              `json:"version"`
			Enabled    bool                `json:"enabled"`
			Runtime    string              `json:"runtime"`
			Grants     map[string]bool     `json:"grants"`
			Reasons    map[string]string   `json:"reasons"`
			Activity   appSecurityActivity `json:"activity"`
			QtApproved bool                `json:"qt_approved"`
		}
		result := make([]appInfo, 0, len(apps))
		for _, app := range apps {
			grants, grantErr := manager.AppPermissionGrantsGet(app.ID)
			if grantErr != nil {
				problem(w, 500, errors.New("cannot read app permissions"))
				return
			}
			result = append(result, appInfo{ID: app.ID, Name: app.Name, Version: app.Version, Enabled: app.Enabled,
				Runtime: app.Runtime, Grants: grants, Reasons: app.PermissionReasons,
				Activity: communityAppActivity.snapshot(app.ID), QtApproved: manager.QtRuntimeApprovalCurrent(app)})
		}
		jsonResponse(w, 200, map[string]any{
			"apps": result, "activity_scope": "requests-since-process-start-including-denied-no-payloads",
			"qt_opt_in":              manager.QtRuntimeConsentGet(),
			"qt_runtime_installable": false, "qt_signed_notes_available": qtguest.Available(), "qt_runtime_reason": "Only the signed Lost Notes catalog package may use the isolated native runtime; general executable QML remains blocked",
			"tidal_playback_public": false, "tidal_reason": "Official TIDAL Player SDK and distribution authorization required",
		})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/qt-consent", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256)
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil || req.Enabled == nil {
			problem(w, 400, errors.New("enabled boolean required"))
			return
		}
		var trailing any
		if decoder.Decode(&trailing) != io.EOF {
			problem(w, 400, errors.New("unexpected JSON"))
			return
		}
		if err := manager.QtRuntimeConsentSet(*req.Enabled); err != nil {
			problem(w, 500, errors.New("cannot persist Qt consent"))
			return
		}
		jsonResponse(w, 200, map[string]any{"qt_opt_in": manager.QtRuntimeConsentGet(), "qt_runtime_installable": false})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/{id}/qt-runtime-approval", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256)
		var req struct {
			Approved *bool  `json:"approved"`
			Version  string `json:"version,omitempty"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil || req.Approved == nil {
			problem(w, 400, errors.New("approved boolean required"))
			return
		}
		var trailing any
		if decoder.Decode(&trailing) != io.EOF {
			problem(w, 400, errors.New("unexpected JSON"))
			return
		}
		state, err := manager.QtRuntimeApprovalSet(r.PathValue("id"), *req.Approved, req.Version)
		if errors.Is(err, pluginapps.ErrQtApprovalVersionChanged) {
			problem(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			problem(w, http.StatusForbidden, errors.New("native Qt approval requires an installed, reviewed Qt application"))
			return
		}
		pluginTouchTokens.revokeApp(r.PathValue("id"))
		jsonResponse(w, 200, map[string]any{"approval": state, "launch_available": state.Approved && qtguest.Available()})
	})
}
