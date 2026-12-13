package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// The wizard never weakens the mandatory first-password gate or introduces
// a second configuration path. All actual changes use the existing Admin APIs.
func (a *API) registerFirstRunRoutes(mux *http.ServeMux) {
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) || (r.Method != http.MethodGet && !sameOriginBrowserTerminal(r)) {
			problem(w, http.StatusForbidden, errors.New("authenticated same-origin Admin required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/first-run", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		state, err := a.Store.FirstRunState()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"pending": state == "pending", "state": state})
	})
	mux.HandleFunc("PUT /api/admin/first-run", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var in struct {
			State string `json:"state"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || (in.State != "completed" && in.State != "dismissed") {
			problem(w, 400, errors.New("invalid setup state"))
			return
		}
		if err := a.Store.FinishFirstRun(in.State); err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"pending": false, "state": in.State})
	})
}
