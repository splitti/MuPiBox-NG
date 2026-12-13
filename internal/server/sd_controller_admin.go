package server

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// SD-controller changes are deliberately independent of EEPROM boot order.
// A USB-first EEPROM setting does NOT prove the system runs from USB, so the
// privileged agent independently verifies both mounted partitions and bus.
func (a *API) registerSDControllerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/system/sd-controller", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 13*time.Second)
		defer cancel()
		status, err := a.Connectivity.SDControllerStatus(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})
	mux.HandleFunc("PUT /api/admin/system/sd-controller", func(w http.ResponseWriter, r *http.Request) {
		// Disabling the SD interface may prevent SD-boot recovery. Do not allow
		// a passwordless Admin UI to trigger potentially unbootable firmware.
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Disabled bool `json:"disabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()
		status, changed, err := a.Connectivity.SetSDControllerDisabled(ctx, input.Disabled)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"status": status, "changed": changed, "reboot_required": changed})
	})
}
