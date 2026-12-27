package server

import (
	"errors"
	"net/http"
	"time"

	"mupibox/internal/store"
)

// The Home Assistant sleep timer that only ends playback (capability
// playback_sleep_timer). It is the box's own sleep timer with the action
// "stop": same fade, stop and lock, same parental rules. The older
// /api/ha/v1/sleep_timer is the power-off timer and stays as it is.
//
// With a sleep timer PIN set, a running timer may be replaced or cancelled only
// with the additional scope parental_control: "control" alone must not get
// around the PIN.

type haPlaybackSleepTimer struct {
	// Available is false while parental control is off: the sleep timer is
	// part of it and would not stop anything.
	Available  bool    `json:"available"`
	Active     bool    `json:"active"`
	EndsAt     *string `json:"ends_at"`
	RemainingS int64   `json:"remaining_s"`
}

func (a *API) haPlaybackSleepTimerAt(now time.Time) haPlaybackSleepTimer {
	status := a.parentalStatusAt(now)
	timer := haPlaybackSleepTimer{Available: status.Enabled}
	if status.Enabled && status.SleepTimerRemaining > 0 {
		ends := status.SleepTimerEndsAt
		timer.Active, timer.EndsAt, timer.RemainingS = true, &ends, status.SleepTimerRemaining
	}
	return timer
}

var (
	errParentalControlOff  = errors.New("parental control is off")
	errParentalScopeNeeded = errors.New("a running timer is protected by the parental PIN")
)

func (a *API) haSetPlaybackSleepTimer(minutes int, now time.Time, parental bool) error {
	settings := a.parentalSettings()
	if !settings.Enabled {
		return errParentalControlOff
	}
	// The "control" scope must not lift a lock that an ended timer left.
	if a.touchSleepLocked(settings) {
		return errTouchSleepLocked
	}
	if !parental && a.parentalStatusAt(now).SleepTimerRemaining > 0 {
		config, err := a.Store.LoadTouchSleepConfig()
		if err != nil {
			return err
		}
		if config.PINHash != "" {
			return errParentalScopeNeeded
		}
	}
	if minutes > 0 {
		return a.changeParentalSleepTimer("sleep_timer", minutes, nil, sleepActionStop, now, false)
	}
	// Cancelling ends only this timer. The power-off timer needs "power".
	a.timerPowerMu.Lock()
	defer a.timerPowerMu.Unlock()
	if a.timerPoweroffAcceptedLocked() {
		return errTimerPoweroffTooLate
	}
	if err := a.storeSleepTimer(time.Time{}, "", "", store.SleepReleaseSettings{}, sleepActionStop); err != nil {
		return err
	}
	a.withdrawSleepPoweroffLocked()
	return nil
}

func (a *API) registerHAPlaybackSleepTimerRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ha/v1/playback_sleep_timer", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "control") {
			return
		}
		a.haPlaybackSleepTimerCommand(w, r)
	})
}

func (a *API) haPlaybackSleepTimerCommand(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Minutes *int `json:"minutes"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if input.Minutes == nil || *input.Minutes < 0 || *input.Minutes > 720 {
		haV1Error(w, http.StatusBadRequest, "invalid_value", "minutes must be an integer from 0 to 720")
		return
	}
	if a.Store == nil {
		haV1Error(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Sleep timer unavailable")
		return
	}
	now := time.Now()
	parental := a.HAV1 != nil && a.HAV1.authorized(haV1Bearer(r), "parental_control")
	err := a.haSetPlaybackSleepTimer(*input.Minutes, now, parental)
	switch {
	case err == nil:
		jsonResponse(w, http.StatusOK, map[string]any{"success": true, "playback_sleep_timer": a.haPlaybackSleepTimerAt(time.Now())})
	case errors.Is(err, errParentalScopeNeeded):
		haV1Error(w, http.StatusForbidden, "insufficient_scope", "Required scope: parental_control")
	case errors.Is(err, errParentalControlOff):
		haV1Error(w, http.StatusConflict, "parental_control_disabled", "Parental control is off on the box")
	case errors.Is(err, errTouchSleepLocked):
		haV1Error(w, http.StatusConflict, "locked", "The box is locked; parents can release it")
	case errors.Is(err, errTimerPoweroffTooLate):
		haV1Error(w, http.StatusConflict, "power_off_in_progress", "The box is already switching off")
	default:
		haV1Error(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Cannot set the sleep timer")
	}
}
