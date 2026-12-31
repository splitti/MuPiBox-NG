package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/store"
)

// Idle power stages. The touch UI runs the idle sequences (it sees the
// touches) and asks for standby or shutdown when the "nothing plays"
// sequence reaches one. The backend checks again that nothing plays and
// that the stage is configured, so a stale UI request can never stop music.
// Idle standby also ignores touch; only the physical power button wakes it.
// A following shutdown stage is executed by the backend itself because the
// UI is frozen during standby.

var errIdlePowerPlaying = errors.New("something is playing")
var errIdleSequenceChanged = errors.New("idle sequence no longer current")

// Idle power follows audible playback, not queue ownership. A paused queue
// remains resumable but uses the configured "nothing plays" sequence.
func (a *API) idleAudioSessionActive() bool {
	return a.idleAudioActive(false)
}

func (a *API) idleAudioActive(fresh bool) bool {
	if a == nil {
		return false
	}
	if a.idleLocalAudioActive() {
		return true
	}
	// Keep the Sendspin ownership/metadata semantics separate from idle power.
	// An explicitly paused session is inactive unless a stream is still
	// running or a transport command is pending. Unknown probes fail closed.
	maActive := a.sendspinSessionActive(fresh)
	a.sendspinProbeMu.Lock()
	blocked := a.sendspinControlPending || (maActive && (a.sendspinProbeAudible ||
		strings.ToLower(maText(a.sendspinProbeMeta["state"])) != "paused"))
	a.sendspinProbeMu.Unlock()
	if blocked {
		return true
	}
	return a.sendspinActivityUncertain() || a.idleLocalAudioActive()
}

func (a *API) idleLocalAudioActive() bool {
	if a.cdImport.running() || a.absImport.running() {
		return true
	}
	if a.Player != nil && a.Player.Status().State == "playing" {
		return true
	}
	return a.Spotify != nil && a.Spotify.Status().Playing() || a.phoneStream().Playing()
}

func hasPowerButton() bool {
	for _, device := range listInputDevices() {
		if device.isPowerButton() {
			return true
		}
	}
	return false
}

// idleShutdownAfterStandby returns the shutdown stage that follows standby.
func idleShutdownAfterStandby(steps []store.IdleStep) (time.Duration, bool) {
	for i, step := range steps {
		if step.Action == "standby" && i+1 < len(steps) && steps[i+1].Action == "shutdown" {
			return time.Duration(steps[i+1].AfterSeconds) * time.Second, true
		}
	}
	return 0, false
}

func idleStageConfigured(steps []store.IdleStep, action string) bool {
	for _, step := range steps {
		if step.Action == action {
			return true
		}
	}
	return false
}

// IdlePower carries out an idle standby or shutdown.
func (a *API) IdlePower(action string) error {
	return a.idlePowerIf(action, nil)
}

// guard is supplied by the display-off continuation and invalidated by a wake.
func (a *API) idlePowerIf(action string, guard func() bool) error {
	settings := a.standbySettings()
	if !idleStageConfigured(settings.Display.IdleStopped, action) {
		return errors.New("idle stage not configured")
	}
	// A ringing box stays as it is: standby would freeze the display that
	// stops the alarm.
	if a.alarmRinging() {
		return nil
	}
	// Refresh the external player graph immediately, even when the UI-state
	// cache says active or idle; a stale cached result must never shut down
	// a stream started in the last two seconds.
	if a.idleAudioActive(true) || a.updateInProgress() {
		return errIdlePowerPlaying
	}
	if guard != nil && !guard() {
		return errIdleSequenceChanged
	}
	// Settings may have changed during the external playback probe.
	settings = a.standbySettings()
	if !idleStageConfigured(settings.Display.IdleStopped, action) {
		return errors.New("idle stage not configured")
	}
	switch action {
	case "standby":
		// With touch wake disabled, an idle standby is unrecoverable unless
		// the configured power button can wake it. Never strand a box.
		if !settings.Power.StandbyEnabled {
			return errors.New("power-button standby is disabled")
		}
		if !hasPowerButton() {
			return errors.New("standby requires a physical power button")
		}
		if guard != nil && !guard() {
			return errIdleSequenceChanged
		}
		if err := a.enterStandbyIf("idle", func() bool {
			return (guard == nil || guard()) && !a.idleAudioSessionActive()
		}); err != nil {
			if errors.Is(err, errIdleSequenceChanged) {
				return err
			}
			log.Printf("standby: idle standby incomplete: %v", err)
		}
		if after, ok := idleShutdownAfterStandby(settings.Display.IdleStopped); ok {
			a.scheduleIdleShutdown(after)
		}
		return nil
	case "shutdown":
		if a.alarmHoldsPower(time.Now()) {
			// Standby instead, and only if the box can be woken by hand.
			log.Printf("idle shutdown: not switching off, an alarm is due")
			if settings.Power.StandbyEnabled && hasPowerButton() {
				return a.enterStandbyIf("idle", func() bool {
					return (guard == nil || guard()) && !a.idleAudioSessionActive()
				})
			}
			return nil
		}
		notePowerEvent("idle-shutdown")
		return a.idleShutdownIf(true, func() bool {
			// A shutdown sound may play for several seconds. Recheck
			// before asking the system agent to actually power off.
			return (guard == nil || guard()) && !a.idleAudioActive(true) &&
				(guard == nil || guard()) && idleStageConfigured(a.standbySettings().Display.IdleStopped, action)
		})
	}
	return errors.New("action must be standby or shutdown")
}

var (
	standbyShutdownUnit  = time.Minute
	standbyShutdownRetry = 5 * time.Minute
)

// scheduleIdleShutdown shuts a box that is still in the same standby down
// after the configured time. It serves idle standby and standby by button.
func (a *API) scheduleIdleShutdown(after time.Duration) {
	a.standby.mu.Lock()
	since := a.standby.since
	a.standby.mu.Unlock()
	a.shutdownStandbySince(since, after)
}

// A retry keeps since: a newer standby has its own timer.
func (a *API) shutdownStandbySince(since time.Time, after time.Duration) {
	time.AfterFunc(after, func() {
		a.standby.mu.Lock()
		same := a.standby.active && a.standby.since.Equal(since)
		a.standby.mu.Unlock()
		if !same {
			return
		}
		if a.idleAudioActive(true) {
			// Also when Music Assistant does not answer right now. Giving up
			// here would leave the box on all night.
			a.shutdownStandbySince(since, standbyShutdownRetry)
			return
		}
		// A wake may have arrived during the fresh external-player probe.
		a.standby.mu.Lock()
		same = a.standby.active && a.standby.since.Equal(since)
		a.standby.mu.Unlock()
		if !same {
			return
		}
		if a.updateInProgress() {
			// Switching off now could leave half-installed packages behind.
			log.Printf("standby: staying on, an update is running")
			a.shutdownStandbySince(since, standbyShutdownRetry)
			return
		}
		if a.alarmHoldsPower(time.Now()) {
			log.Printf("standby: staying in standby, an alarm is due")
			return
		}
		log.Printf("standby: still in standby, shutting down")
		notePowerEvent("idle-shutdown (standby)")
		if err := a.idleShutdown(false); err != nil {
			log.Printf("standby: idle shutdown failed: %v", err)
		}
	})
}

// idleShutdown powers off; sound only when the box is awake.
func (a *API) idleShutdown(sound bool) error {
	return a.idleShutdownIf(sound, nil)
}

func (a *API) idleShutdownIf(sound bool, guard func() bool) error {
	if a.Connectivity == nil {
		return errors.New("system agent unavailable")
	}
	if sound {
		if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
			log.Printf("idle shutdown: shutdown sound failed: %v", err)
		}
	} else {
		a.shutdownSoundPlayed.Store(true)
		a.systemSoundPlayer().claimShutdown(true)
	}
	if guard != nil && !guard() {
		a.resetShutdownSoundGuard()
		return errors.New("idle shutdown no longer safe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, "poweroff", "idle"); err != nil {
		a.resetShutdownSoundGuard()
		return err
	}
	return nil
}

func (a *API) registerIdlePowerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ui/idle-power", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("idle power is local-only"))
			return
		}
		var input struct {
			Action string `json:"action"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Action != "standby" && input.Action != "shutdown" {
			problem(w, http.StatusBadRequest, errors.New("action must be standby or shutdown"))
			return
		}
		if err := a.IdlePower(input.Action); err != nil {
			status := http.StatusConflict
			if !errors.Is(err, errIdlePowerPlaying) && err.Error() != "idle stage not configured" {
				status = http.StatusBadGateway
			}
			problem(w, status, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"action": input.Action})
	})
}
