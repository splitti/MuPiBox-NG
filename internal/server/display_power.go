package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (a *API) registerDisplayPowerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ui/display/backlight", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("display backlight control is local-only"))
			return
		}
		var input struct {
			Power       string `json:"power"`
			Brightness  int    `json:"brightness"`
			IdlePlaying *bool  `json:"idle_playing"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		input.Power = strings.ToLower(strings.TrimSpace(input.Power))
		if input.Power != "on" && input.Power != "off" {
			problem(w, http.StatusBadRequest, errors.New("display power must be on or off"))
			return
		}
		if input.Brightness < 1 || input.Brightness > 100 {
			problem(w, http.StatusBadRequest, errors.New("display brightness must be 1..100"))
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("display hardware management unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		status, err := a.Connectivity.SetDisplayBacklight(ctx, input.Power, input.Brightness)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if input.Power == "off" {
			playing := a.idleAudioSessionActive()
			if input.IdlePlaying != nil {
				playing = *input.IdlePlaying
			}
			a.runBackground(func(context.Context) { a.switchDisplaySignalOff(playing) })
		} else {
			a.keepDisplaySignal()
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("POST /api/ui/illumination", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("illumination control is local-only"))
			return
		}
		var input struct {
			Brightness int `json:"brightness"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Brightness < 0 || input.Brightness > 100 {
			problem(w, http.StatusBadRequest, errors.New("illumination brightness must be 0..100"))
			return
		}
		available, err := a.SetLEDBrightness(input.Brightness)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"hardware_available": available,
			"brightness":         input.Brightness,
		})
	})
}
