package server

import (
	"errors"
	"log"
	"mime"
	"net/http"
	"time"

	"mupibox/internal/store"
)

var (
	errTouchSleepLocked       = errors.New("parent controls required to lift an active lock")
	errSleepActionUnavailable = errors.New("this box cannot carry out the sleep timer action")
)

// changeParentalSleepTimer starts, replaces or cancels the sleep timer. end is
// the action at its end, empty for "stop". Cancelling also cancels the Home
// Assistant power-off timer, see timer_poweroff.go.
func (a *API) changeParentalSleepTimer(action string, minutes int, override *store.SleepReleaseSettings, end string, now time.Time, touch bool) error {
	if action != "cancel_sleep_timer" && (action != "sleep_timer" || minutes < 1 || minutes > 720) {
		return errors.New("minutes must be 1..720")
	}
	if end == "" {
		end = sleepActionStop
	}
	if action == "sleep_timer" && !a.sleepTimerActionAvailable(end) {
		return errSleepActionUnavailable
	}
	settings := a.parentalSettings()
	policy := settings.SleepRelease
	if override != nil {
		policy = *override
	}
	var ends time.Time
	var endsAt, releaseAt string
	if action == "sleep_timer" {
		if err := policy.Validate(); err != nil {
			return err
		}
		ends = now.Add(time.Duration(minutes) * time.Minute).Truncate(time.Second)
		release := parentalSleepReleaseAt(policy, ends)
		if policy.Mode != "" && policy.Mode != "manual" && release.IsZero() {
			return errors.New("cannot resolve sleep release time")
		}
		endsAt = ends.Format(time.RFC3339)
		if !release.IsZero() {
			releaseAt = release.Format(time.RFC3339)
		}
	}
	a.timerPowerMu.Lock()
	defer a.timerPowerMu.Unlock()
	if a.timerPoweroffAcceptedLocked() {
		return errTimerPoweroffTooLate
	}
	if touch && !settings.Enabled {
		return errTouchSleepLocked
	}
	if touch && a.touchSleepLocked(settings) {
		// The display cannot lift a lock, but it may keep the box from
		// switching off, for example while the shutdown sound plays.
		if action != "cancel_sleep_timer" || !a.timerPoweroffPendingLocked() {
			return errTouchSleepLocked
		}
		a.dropSleepTimerPoweroffLocked()
		return a.clearHAPoweroffTimer()
	}
	if err := a.storeSleepTimer(ends, endsAt, releaseAt, policy, end); err != nil {
		return err
	}
	a.withdrawSleepPoweroffLocked() // a replaced timer must not switch the box off
	if action == "cancel_sleep_timer" {
		return a.clearHAPoweroffTimer()
	}
	return nil
}

func (a *API) touchSleepLocked(settings store.ParentalControlSettings) bool {
	a.parentalRuntimeMu.Lock()
	current := a.loadParentalRuntimeLocked()
	a.parentalRuntimeMu.Unlock()
	a.alignSleepTimer(&current)
	return parentalPolicyStatus(settings, current, time.Now()).Locked
}

func (a *API) storeSleepTimer(ends time.Time, endsAt, releaseAt string, policy store.SleepReleaseSettings, end string) error {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	current := a.loadParentalRuntimeLocked()
	current.SleepTimerEndsAt, current.SleepReleaseAt = endsAt, releaseAt
	current.SleepTimerBoundTo = "" // normalizing drops everything of the old timer
	current = store.NormalizeParentalRuntime(current)
	if endsAt != "" {
		// Without the boot clock a timer that only stops still works on the
		// wall clock, as before. The other actions must not run on it.
		if err := a.bindSleepTimer(&current, ends, policy, end); err != nil && end != sleepActionStop {
			return err
		}
	}
	if err := a.Store.SaveParentalRuntime(current); err != nil {
		return err
	}
	a.parentalRuntime = current
	return nil
}

func (a *API) touchSleepStatus(status ParentalControlStatus, now time.Time) ParentalControlStatus {
	if a.Store != nil {
		if timer, err := a.nextTimerPoweroffAt(now); err == nil && timer.Active {
			status.PoweroffTimerRemaining = timer.RemainingS
		}
		if status.PoweroffTimerRemaining == 0 && a.timerPoweroffFiring() {
			status.PoweroffTimerRemaining = 1 // can still be cancelled
		}
		if c, err := a.Store.LoadTouchSleepConfig(); err == nil {
			status.TouchSleepEnabled = c.Enabled && status.Enabled
			status.TouchSleepPINRequired = c.PINHash != "" && touchTimerRunning(status)
			status.TouchAlarmSetup = a.alarmTouchAllowed(c.PINHash)
			status.TouchPINSet = c.PINHash != ""
		}
	}
	return status
}

// checkTouchPIN answers a wrong PIN itself. The caller holds touchSleepMu.
func (a *API) checkTouchPIN(w http.ResponseWriter, hash, pin string, now time.Time) bool {
	if now.Before(a.touchSleepBlockedUntil) {
		haV1Error(w, 429, "cooldown", "Try again in one minute")
		return false
	}
	if !validProfilePIN(pin) || !verifyAdminPassword(hash, "sleep-pin:"+pin) {
		if pin != "" { // no PIN entered is not a guess
			a.touchSleepPINFailures++
		}
		if a.touchSleepPINFailures >= 5 {
			a.touchSleepPINFailures = 0
			a.touchSleepBlockedUntil = now.Add(time.Minute)
		}
		haV1Error(w, 403, "invalid_pin", "Incorrect PIN")
		return false
	}
	a.touchSleepPINFailures = 0
	return true
}

// touchTimerRunning: with a PIN set, starting a timer is free only while none
// runs. Replacing one would otherwise get around it with a longer timer.
func touchTimerRunning(status ParentalControlStatus) bool {
	return status.SleepTimerRemaining > 0 || status.PoweroffTimerRemaining > 0
}

// trustedTouchSleepRequest accepts only the box's own display.
func trustedTouchSleepRequest(r *http.Request) bool {
	_, remote := remoteAppScope(r.Context())
	return !remote && touchRequestIsLocal(r) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == ""
}

func (a *API) touchSleepAdminState(c store.TouchSleepConfig) map[string]any {
	action := c.DefaultAction
	if action == "" {
		action = sleepActionStop
	}
	return map[string]any{
		"enabled": c.Enabled, "pin_required": c.PINHash != "", "default_action": action,
		"remember_action": c.RememberAction, "fade_out": !c.NoFade, "actions": a.sleepTimerActions(),
	}
}

func (a *API) registerTouchSleepRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/parental/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		_, protected, err := a.adminPasswordHash()
		if a.Store == nil || err != nil || !protected || !a.adminAuthenticated(r) {
			haV1Error(w, 403, "forbidden", "Authenticated administrator required")
			return
		}
		var in struct {
			Enabled        bool    `json:"enabled"`
			PIN            *string `json:"pin"`
			DefaultAction  *string `json:"default_action"`
			RememberAction *bool   `json:"remember_action"`
			FadeOut        *bool   `json:"fade_out"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if in.DefaultAction != nil && *in.DefaultAction != sleepActionStop && *in.DefaultAction != sleepActionStandby && *in.DefaultAction != sleepActionPoweroff {
			haV1Error(w, 400, "invalid_value", "default_action must be stop, standby or poweroff")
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
		if in.DefaultAction != nil {
			c.DefaultAction = *in.DefaultAction
		}
		if in.RememberAction != nil {
			if c.RememberAction = *in.RememberAction; !c.RememberAction {
				c.LastAction = ""
			}
		}
		if in.FadeOut != nil {
			c.NoFade = !*in.FadeOut
		}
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
		jsonResponse(w, 200, a.touchSleepAdminState(c))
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
		jsonResponse(w, 200, a.touchSleepAdminState(c))
	})
	// What the timer dialog on the display can offer, read when it opens.
	mux.HandleFunc("GET /api/parental-control/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		if !trustedTouchSleepRequest(r) {
			haV1Error(w, 403, "forbidden", "Trusted local UI required")
			return
		}
		var c store.TouchSleepConfig
		err := errors.New("no store")
		if a.Store != nil {
			c, err = a.Store.LoadTouchSleepConfig()
		}
		if err != nil || !c.Enabled {
			haV1Error(w, 403, "forbidden", "Touch sleep timer disabled")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		required := a.parentalStatusAt(time.Now()).TouchSleepPINRequired
		jsonResponse(w, 200, map[string]any{"actions": a.sleepTimerActions(), "action": a.preselectedSleepAction(c), "pin_required": required})
	})
	// The same PIN guards the optional switch-off symbol in the status bar.
	mux.HandleFunc("POST /api/parental-control/touch-pin", func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !trustedTouchSleepRequest(r) || err != nil || media != "application/json" {
			haV1Error(w, 403, "forbidden", "Trusted local UI required")
			return
		}
		var in struct {
			PIN string `json:"pin"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		a.touchSleepMu.Lock()
		defer a.touchSleepMu.Unlock()
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Settings unavailable")
			return
		}
		c, err := a.Store.LoadTouchSleepConfig()
		if err != nil {
			haV1Error(w, 500, "unavailable", "Settings unavailable")
			return
		}
		if c.PINHash == "" {
			haV1Error(w, 409, "no_pin", "Set a sleep timer PIN first")
			return
		}
		if !a.checkTouchPIN(w, c.PINHash, in.PIN, time.Now()) {
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/parental-control/touch-sleep", func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !trustedTouchSleepRequest(r) || err != nil || media != "application/json" {
			haV1Error(w, 403, "forbidden", "Trusted local UI required")
			return
		}
		var in struct {
			Minutes *int   `json:"minutes"`
			PIN     string `json:"pin"`
			Action  string `json:"action"` // empty: stop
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
		if c.PINHash != "" && (*in.Minutes == 0 || touchTimerRunning(a.parentalStatusAt(now))) {
			if !a.checkTouchPIN(w, c.PINHash, in.PIN, now) {
				return
			}
		}
		action := "sleep_timer"
		if *in.Minutes == 0 {
			action = "cancel_sleep_timer"
		}
		if err := a.changeParentalSleepTimer(action, *in.Minutes, nil, in.Action, now, true); err != nil {
			switch {
			case errors.Is(err, errTouchSleepLocked):
				haV1Error(w, 409, "locked", "Parent controls required to lift an active lock")
			case errors.Is(err, errTimerPoweroffTooLate):
				haV1Error(w, 409, "power_off_in_progress", "The box is already switching off")
			case errors.Is(err, errSleepActionUnavailable):
				haV1Error(w, 400, "action_unavailable", "This box cannot carry out the action")
			default:
				haV1Error(w, 400, "invalid_value", "Invalid sleep timer")
			}
			return
		}
		if c.RememberAction && action == "sleep_timer" && in.Action != "" && in.Action != c.LastAction {
			c.LastAction = in.Action
			if err := a.Store.SaveTouchSleepConfig(c); err != nil {
				log.Printf("sleep timer: cannot remember the action: %v", err)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, a.parentalStatusAt(time.Now()))
	})
}
