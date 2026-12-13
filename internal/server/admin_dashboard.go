package server

import (
	"errors"
	"mupibox/internal/store"
	"net/http"
)

func (a *API) registerAdminDashboardRoutes(mux *http.ServeMux) {
	// The preference controls visibility only; API authorization is unchanged.
	for _, method := range []string{"GET", "POST", "PUT"} {
		mux.HandleFunc(method+" /api/admin/expert-mode", func(w http.ResponseWriter, r *http.Request) {
			if a.Store == nil {
				problem(w, 503, errors.New("settings database unavailable"))
				return
			}
			if r.Method != http.MethodGet {
				var input struct {
					Enabled *bool `json:"enabled"`
				}
				if err := decode(w, r, &input); err != nil {
					problem(w, 400, err)
					return
				}
				if input.Enabled == nil {
					problem(w, 400, errors.New("enabled must be a boolean"))
					return
				}
				if err := a.Store.SaveAdminExpertMode(*input.Enabled, r.Method == http.MethodPost); err != nil {
					problem(w, 500, err)
					return
				}
			}
			enabled, err := a.Store.LoadAdminExpertMode()
			if err != nil {
				problem(w, 500, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			jsonResponse(w, 200, map[string]any{"enabled": enabled})
		})
	}

	mux.HandleFunc("GET /api/admin/dashboard/favorites", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("settings database unavailable"))
			return
		}
		routes, err := a.Store.LoadAdminFavorites()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"routes": routes})
	})
	mux.HandleFunc("PUT /api/admin/dashboard/favorites", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("settings database unavailable"))
			return
		}
		var input struct {
			Routes []string `json:"routes"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		if err := a.Store.SaveAdminFavorites(input.Routes); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"routes": input.Routes})
	})

	mux.HandleFunc("GET /api/admin/dashboard/widgets", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("settings database unavailable"))
			return
		}
		widgets, err := a.Store.LoadAdminDashboardWidgets()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, widgets)
	})
	mux.HandleFunc("PUT /api/admin/dashboard/widgets", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("settings database unavailable"))
			return
		}
		var input store.AdminDashboardWidgets
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		if err := a.Store.SaveAdminDashboardWidgets(input); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, input)
	})

}
