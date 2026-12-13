package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"mupibox/internal/connectivity"
)

const remoteDisplayDuration = 15 * time.Minute

type remoteDisplayAdminStatus struct {
	connectivity.RemoteDisplayStatus
	RequiresPassword bool `json:"requires_password"`
	Rotation         int  `json:"rotation"`
}

func (a *API) remoteDisplayPasswordConfigured(w http.ResponseWriter) bool {
	_, protected, err := a.adminPasswordHash()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return false
	}
	if !protected {
		problem(w, http.StatusConflict, errors.New("configure an admin password before enabling remote display"))
		return false
	}
	return true
}

// Qt Quick rotates its scene on portrait-native DSI panels, but kmsgrab
// captures the unrotated KMS plane. Tell the browser the exact scene angle
// so the preview can apply its inverse without changing the physical screen.
func (a *API) remoteDisplaySceneRotation() int {
	status := collectDisplayAdminStatus()
	return a.selectedNativeUIRotation(status.Connectors, status.ActiveProfile)
}

func (a *API) registerRemoteDisplayRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/remote-display", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		_, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		status, err := a.Connectivity.RemoteDisplayStatus(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, remoteDisplayAdminStatus{
			RemoteDisplayStatus: status,
			RequiresPassword:    !protected,
			Rotation:            a.remoteDisplaySceneRotation(),
		})
	})

	mux.HandleFunc("PUT /api/admin/remote-display", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Enabled && !a.remoteDisplayPasswordConfigured(w) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		status, err := a.Connectivity.SetRemoteDisplay(ctx, input.Enabled, remoteDisplayDuration)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, remoteDisplayAdminStatus{
			RemoteDisplayStatus: status,
			RequiresPassword:    false,
			Rotation:            a.remoteDisplaySceneRotation(),
		})
	})

	mux.HandleFunc("GET /api/admin/remote-display/frame", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		if !a.remoteDisplayPasswordConfigured(w) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		frame, err := a.Connectivity.RemoteDisplayFrame(ctx)
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(frame)
	})

	mux.HandleFunc("POST /api/admin/remote-display/touch", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		if !a.remoteDisplayPasswordConfigured(w) {
			return
		}
		var input struct {
			Phase string `json:"phase"`
			X     int    `json:"x"`
			Y     int    `json:"y"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Phase != "down" && input.Phase != "move" && input.Phase != "up" && input.Phase != "cancel" {
			problem(w, http.StatusBadRequest, errors.New("phase must be down, move, up or cancel"))
			return
		}
		if input.X < 0 || input.X >= 800 || input.Y < 0 || input.Y >= 480 {
			problem(w, http.StatusBadRequest, errors.New("touch coordinates out of range"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := a.Connectivity.RemoteTouch(ctx, input.Phase, input.X, input.Y); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
