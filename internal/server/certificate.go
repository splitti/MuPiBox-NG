package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"mupibox/internal/certificate"
)

const certificatePath = "/api/admin/system/certificate"

func (a *API) certificateOperation(w http.ResponseWriter, r *http.Request, action string, settings *certificate.Settings, enabled bool) {
	if a.Connectivity == nil {
		problem(w, 503, errors.New("system agent unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	status, err := a.Connectivity.Certificate(ctx, action, settings, enabled)
	if err != nil {
		problem(w, 400, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, 200, status)
}

// Same rules as for WireGuard: a signed-in administrator, and changes only
// over an encrypted connection because they carry DNS credentials.
func (a *API) registerCertificateRoutes(mux *http.ServeMux) {
	route := func(pattern string, mutating bool, next func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if a.authorizeSecret(w, r, mutating, "certificate") {
				next(w, r)
			}
		})
	}
	route("GET "+certificatePath, false, func(w http.ResponseWriter, r *http.Request) {
		a.certificateOperation(w, r, "certificate-status", nil, false)
	})
	route("PUT "+certificatePath, true, func(w http.ResponseWriter, r *http.Request) {
		var settings certificate.Settings
		if decode(w, r, &settings) != nil {
			problem(w, 400, errors.New("invalid certificate settings")) // never echo the input
			return
		}
		a.certificateOperation(w, r, "certificate-update", &settings, false)
	})
	route("DELETE "+certificatePath, true, func(w http.ResponseWriter, r *http.Request) {
		a.certificateOperation(w, r, "certificate-remove", nil, false)
	})
	route("POST "+certificatePath+"/test", true, func(w http.ResponseWriter, r *http.Request) {
		a.certificateOperation(w, r, "certificate-test", nil, false)
	})
	route("POST "+certificatePath+"/enabled", true, func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if decode(w, r, &input) != nil || input.Enabled == nil {
			problem(w, 400, errors.New("enabled is required"))
			return
		}
		a.certificateOperation(w, r, "certificate-enable", nil, *input.Enabled)
	})
}
