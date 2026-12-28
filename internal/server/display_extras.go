package server

import (
	"errors"
	"net/http"

	"mupibox/internal/store"
)

func (a *API) displayExtras() store.DisplayExtras {
	if a.Store == nil {
		return store.DisplayExtras{}
	}
	v, err := a.Store.DisplayExtras()
	if err != nil {
		return store.DisplayExtras{}
	}
	return v
}

func (a *API) registerDisplayExtrasRoutes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter) bool {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("settings are not persistent"))
		}
		return a.Store != nil
	}
	mux.HandleFunc("GET /api/admin/display-extras", func(w http.ResponseWriter, _ *http.Request) {
		if ready(w) {
			jsonResponse(w, http.StatusOK, a.displayExtras())
		}
	})
	mux.HandleFunc("PUT /api/admin/display-extras", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		var v store.DisplayExtras
		if err := decode(w, r, &v); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := v.Normalize(); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveDisplayExtras(v); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, v)
	})
}
