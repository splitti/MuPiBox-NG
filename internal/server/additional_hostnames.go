package server

import (
	"errors"
	"net/http"
	"strings"

	"mupibox/internal/store"
)

func (a *API) registerAdditionalHostnameRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/system/additional-hostnames", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("persistent store unavailable"))
			return
		}
		names, err := a.Store.LoadAdditionalHostnames()
		if err != nil {
			problem(w, 500, errors.New("settings unavailable"))
			return
		}
		jsonResponse(w, 200, map[string]string{"additional_hostnames": strings.Join(names, ", ")})
	})
	mux.HandleFunc("PUT /api/admin/system/additional-hostnames", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			Names *string `json:"additional_hostnames"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		if input.Names == nil {
			problem(w, 400, errors.New("additional_hostnames is required"))
			return
		}
		names, err := store.AdditionalHostnames(*input.Names)
		if err != nil {
			problem(w, 400, err)
			return
		}
		// An additional public DNS name is a trust decision. Require an Admin
		// password for granting it; clearing the list remains possible.
		if len(names) > 0 && !a.requireAdminProtected(w, r) {
			return
		}
		previous, err := a.Store.LoadAdditionalHostnames()
		canonical := strings.Join(names, ", ")
		changed := err != nil || strings.Join(previous, ", ") != canonical
		if changed {
			if err := a.Store.SaveAdditionalHostnames(canonical); err != nil {
				problem(w, 500, err)
				return
			}
		}
		jsonResponse(w, 200, map[string]any{"additional_hostnames": canonical, "changed": changed, "restart_required": true})
	})
}
