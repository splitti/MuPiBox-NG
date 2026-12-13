package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"mupibox/internal/connectivity"
)

func (a *API) StartScreenCast(ctx context.Context) (connectivity.ScreenCastStatus, error) {
	if a.Connectivity == nil {
		return connectivity.ScreenCastStatus{}, errors.New("system agent unavailable")
	}
	return a.Connectivity.StartScreenCastRotated(ctx, a.remoteDisplaySceneRotation())
}

func (a *API) ScreenCastStatus(ctx context.Context) (connectivity.ScreenCastStatus, error) {
	if a.Connectivity == nil {
		return connectivity.ScreenCastStatus{}, errors.New("system agent unavailable")
	}
	status, err := a.Connectivity.ScreenCastStatus(ctx)
	if err != nil {
		return status, err
	}
	return decorateScreenCastAudioStatus(status), nil
}

func (a *API) StopScreenCast(ctx context.Context) connectivity.ScreenCastStatus {
	if a.Connectivity == nil {
		return connectivity.ScreenCastStatus{Error: "system agent unavailable"}
	}
	return stopScreenCastWithAudio(ctx, a.Connectivity)
}

func (a *API) registerScreenCastRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/screencast", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		status, err := a.ScreenCastStatus(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/admin/screencast/start", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		// Empty-body requests remain backwards compatible (video only).
		// The Admin UI explicitly requests the PipeWire output monitor.
		var settings struct {
			RecordAudio bool `json:"record_audio"`
		}
		if r.ContentLength != 0 {
			dec := json.NewDecoder(io.LimitReader(r.Body, 2048))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&settings); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
			if err := dec.Decode(new(any)); err != io.EOF {
				problem(w, http.StatusBadRequest, errors.New("invalid trailing data"))
				return
			}
		}
		status, err := startScreenCastWithAudio(ctx, a, settings.RecordAudio)
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, status)
	})
	mux.HandleFunc("POST /api/admin/screencast/stop", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		status := a.StopScreenCast(ctx)
		code := http.StatusOK
		if status.Error != "" {
			code = http.StatusServiceUnavailable
		}
		jsonResponse(w, code, status)
	})
}
