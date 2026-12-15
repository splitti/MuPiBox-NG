package server

import (
	"errors"
	"mime"
	"net/http"
	"time"

	"mupibox/internal/store"
)

var errTouchSleepLocked = errors.New("parent controls required to lift an active lock")

func (a *API) changeParentalSleepTimer(action string, minutes int, override *store.SleepReleaseSettings, now time.Time, touch bool) error {
	if action != "cancel_sleep_timer" && (action != "sleep_timer" || minutes < 1 || minutes > 720) {
		return errors.New("minutes must be 1..720")
	}
	settings := a.parentalSettings()
	policy := settings.SleepRelease
	if override != nil {
		policy = *override
	}
	var endsAt, releaseAt string
	if action == "sleep_timer" {
		if err := policy.Validate(); err != nil {
			return err
		}
		ends := now.Add(time.Duration(minutes) * time.Minute)
		release := parentalSleepReleaseAt(policy, ends)
		if policy.Mode != "" && policy.Mode != "manual" && release.IsZero() {
			return errors.New("cannot resolve sleep release time")
		}
		endsAt = ends.Format(time.RFC3339)
		if !release.IsZero() {
			releaseAt = release.Format(time.RFC3339)
		}
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	current := a.loadParentalRuntimeLocked()
	if touch && (!settings.Enabled || parentalPolicyStatus(settings, current, time.Now()).Locked) {
		return errTouchSleepLocked
	}
	current.SleepTimerEndsAt = endsAt
	current.SleepReleaseAt = releaseAt
	if err := a.Store.SaveParentalRuntime(current); err != nil {
		return err
	}
	a.parentalRuntime = current
	return nil
}

func (a *API) touchSleepStatus(status ParentalControlStatus) ParentalControlStatus {
	if a.Store != nil {
		if c, err := a.Store.LoadTouchSleepConfig(); err == nil {
			status.TouchSleepEnabled = c.Enabled && status.Enabled
			status.TouchSleepPINRequired = c.PINHash != ""
		}
	}
	return status
}

func (a *API) registerTouchSleepRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/parental/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		_, protected, err := a.adminPasswordHash()
		if a.Store == nil || err != nil || !protected || !a.adminAuthenticated(r) {
			haV1Error(w, 403, "forbidden", "Authenticated administrator required")
			return
		}
		var in struct {
			Enabled bool    `json:"enabled"`
			PIN     *string `json:"pin"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		a.touchSleepMu.Lock()
		defer a.touchSleepMu.Unlock()
		c, err := a.Store.LoadTouchSleepConfig()
		if err == nil && in.PIN != nil {
			if *in.PIN == "" {
				c.PINHash = ""
			} else if !validProfilePIN(*in.PIN) {
				haV1Error(w, 400, "invalid_pin", "PIN must contain four digits")
				return
			} else {
				c.PINHash, err = hashAdminPassword("sleep-pin:" + *in.PIN)
			}
		}
		c.Enabled = in.Enabled
		if err == nil {
			err = a.Store.SaveTouchSleepConfig(c)
		}
		if err != nil {
			haV1Error(w, 503, "unavailable", "Cannot save sleep timer settings")
			return
		}
		a.touchSleepPINFailures = 0
		a.touchSleepBlockedUntil = time.Time{}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]bool{"enabled": c.Enabled, "pin_required": c.PINHash != ""})
	})
	mux.HandleFunc("GET /api/admin/parental/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		_, protected, err := a.adminPasswordHash()
		if a.Store == nil || err != nil || !protected || !a.adminAuthenticated(r) {
			haV1Error(w, 403, "forbidden", "Authenticated administrator required")
			return
		}
		c, err := a.Store.LoadTouchSleepConfig()
		if err != nil {
			haV1Error(w, 503, "unavailable", "Cannot load sleep timer settings")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]bool{"enabled": c.Enabled, "pin_required": c.PINHash != ""})
	})
	mux.HandleFunc("POST /api/parental-control/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		_, remote := remoteAppScope(r.Context())
		if remote || !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || err != nil || media != "application/json" {
			haV1Error(w, 403, "forbidden", "Trusted local UI required")
			return
		}
		var in struct {
			Minutes *int   `json:"minutes"`
			PIN     string `json:"pin"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if in.Minutes == nil || *in.Minutes < 0 || *in.Minutes > 720 || len(in.PIN) > 4 {
			haV1Error(w, 400, "invalid_value", "Invalid timer request")
			return
		}
		a.touchSleepMu.Lock()
		defer a.touchSleepMu.Unlock()
		if a.Store == nil || !a.parentalSettings().Enabled {
			haV1Error(w, 403, "forbidden", "Touch sleep timer disabled")
			return
		}
		c, err := a.Store.LoadTouchSleepConfig()
		if err != nil || !c.Enabled {
			haV1Error(w, 403, "forbidden", "Touch sleep timer disabled")
			return
		}
		now := time.Now()
		if c.PINHash != "" {
			if now.Before(a.touchSleepBlockedUntil) {
				haV1Error(w, 429, "cooldown", "Try again in one minute")
				return
			}
			if !validProfilePIN(in.PIN) || !verifyAdminPassword(c.PINHash, "sleep-pin:"+in.PIN) {
				a.touchSleepPINFailures++
				if a.touchSleepPINFailures >= 5 {
					a.touchSleepPINFailures = 0
					a.touchSleepBlockedUntil = now.Add(time.Minute)
				}
				haV1Error(w, 403, "invalid_pin", "Incorrect PIN")
				return
			}
			a.touchSleepPINFailures = 0
		}
		action := "sleep_timer"
		if *in.Minutes == 0 {
			action = "cancel_sleep_timer"
		}
		if err := a.changeParentalSleepTimer(action, *in.Minutes, nil, now, true); err != nil {
			if errors.Is(err, errTouchSleepLocked) {
				haV1Error(w, 409, "locked", "Parent controls required to lift an active lock")
				return
			}
			haV1Error(w, 400, "invalid_value", "Invalid sleep timer")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, a.parentalStatusAt(time.Now()))
	})
}
