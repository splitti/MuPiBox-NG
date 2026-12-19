package server

import (
	"context"
	"errors"
	"log"
	"time"

	"mupibox/internal/store"
)

// Two timers can switch the box off: the sleep timer with the action
// "poweroff" and the Home Assistant power-off timer. Their rules:
//
//   - The earlier deadline wins. Only one power-off is handed to the system
//     agent; it ends the other timer's power-off as well.
//   - Cancelling either timer cancels every timer-driven power-off, so none
//     comes as a surprise later. A cancel from Home Assistant keeps the sleep
//     timer's stop and lock: its "power" scope must not bypass the parental PIN.
//   - A cancel still works while the shutdown sound plays. Once the agent has
//     accepted the power-off it is reported as too late.
//   - A failed power-off is dropped, never repeated.
//
// The power button, a critical battery and the idle shutdown do not wait for
// any of this.
//
// Lock order: timerFireMu, timerPowerMu, then haPoweroffTimerMu or
// parentalRuntimeMu.

var (
	errTimerPoweroffWithdrawn   = errors.New("the timer was cancelled or replaced")
	errTimerPoweroffTooLate     = errors.New("the box is already switching off")
	errTimerPoweroffUnavailable = errors.New("system agent unavailable")
)

// timerPoweroffGrace: an accepted power-off normally ends this process within
// seconds. If the box still runs after this time, timers work again.
const timerPoweroffGrace = 2 * time.Minute

func (a *API) timerPoweroffAcceptedLocked() bool {
	return !a.timerPowerAcceptedAt.IsZero() && time.Since(a.timerPowerAcceptedAt) < timerPoweroffGrace
}

// timerPoweroff is the only way a timer switches the box off. wanted is asked
// again after the shutdown sound, under the lock every cancel takes.
func (a *API) timerPoweroff(sound bool, wanted func() bool) error {
	// Both timers may be due at once: the second one waits for the first and
	// its sound instead of cutting it short.
	a.timerFireMu.Lock()
	defer a.timerFireMu.Unlock()
	if a.Connectivity == nil {
		return errTimerPoweroffUnavailable
	}
	a.timerPowerMu.Lock()
	accepted, still := a.timerPoweroffAcceptedLocked(), wanted()
	a.timerPowerMu.Unlock()
	if accepted {
		return nil
	}
	if !still {
		return errTimerPoweroffWithdrawn
	}
	if sound {
		if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
			log.Printf("timer power-off: shutdown sound failed: %v", err)
		}
	} else {
		a.shutdownSoundPlayed.Store(true)
		a.systemSoundPlayer().claimShutdown(true)
	}
	a.timerPowerMu.Lock()
	defer a.timerPowerMu.Unlock()
	if !wanted() {
		a.resetShutdownSoundGuard()
		return errTimerPoweroffWithdrawn
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, "poweroff", "timer"); err != nil {
		a.resetShutdownSoundGuard()
		return err
	}
	a.timerPowerAcceptedAt = time.Now()
	// Do not repeat a completed countdown after the next boot.
	if err := a.clearHAPoweroffTimer(); err != nil {
		log.Printf("timer power-off: cannot clear the Home Assistant timer: %v", err)
	}
	a.dropSleepTimerPoweroffLocked()
	return nil
}

// dropSleepTimerPoweroffLocked turns a sleep timer that would switch the box
// off into one that only stops playback, and withdraws a power-off whose
// shutdown sound is playing. The caller holds timerPowerMu.
func (a *API) dropSleepTimerPoweroffLocked() {
	a.withdrawSleepPoweroffLocked()
	a.parentalRuntimeMu.Lock()
	armed := a.loadParentalRuntimeLocked().SleepTimerAction == sleepActionPoweroff
	a.parentalRuntimeMu.Unlock()
	if armed {
		a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.SleepTimerAction = "" })
	}
}

// withdrawSleepPoweroffLocked stops a sleep timer power-off whose shutdown
// sound is playing. The caller holds timerPowerMu.
func (a *API) withdrawSleepPoweroffLocked() {
	a.sleepPoweroffGen++
	a.sleepPoweroffFiring.Store(false)
}

// timerPoweroffFiring: a timer has expired, its shutdown sound plays and
// nobody has cancelled it.
func (a *API) timerPoweroffFiring() bool {
	if a.sleepPoweroffFiring.Load() {
		return true
	}
	a.haPoweroffTimerMu.Lock()
	defer a.haPoweroffTimerMu.Unlock()
	if !a.haPoweroffTimerFiring {
		return false
	}
	state, err := a.Store.LoadPoweroffTimer()
	return err == nil && state.EndsAt != ""
}

// timerPoweroffPendingLocked: would a timer still switch the box off, or is
// it doing so right now?
func (a *API) timerPoweroffPendingLocked() bool {
	if a.timerPoweroffFiring() {
		return true
	}
	a.parentalRuntimeMu.Lock()
	armed := a.loadParentalRuntimeLocked().SleepTimerAction == sleepActionPoweroff
	a.parentalRuntimeMu.Unlock()
	if armed || a.Store == nil {
		return armed
	}
	state, err := a.Store.LoadPoweroffTimer()
	return err == nil && state.EndsAt != ""
}

func (a *API) clearHAPoweroffTimer() error {
	if a.Store == nil {
		return nil
	}
	a.haPoweroffTimerMu.Lock()
	defer a.haPoweroffTimerMu.Unlock()
	state, err := a.Store.LoadPoweroffTimer()
	if err == nil && state.EndsAt == "" {
		return nil // nothing to write
	}
	return a.Store.SavePoweroffTimer(store.PoweroffTimerState{})
}

// nextTimerPoweroffAt is the power-off the box is heading for: the earlier of
// both timers. Home Assistant and the display show the same.
func (a *API) nextTimerPoweroffAt(now time.Time) (haPoweroffTimerStatus, error) {
	status, err := a.haPoweroffTimerStatusAt(now)
	if err != nil {
		return status, err
	}
	a.parentalRuntimeMu.Lock()
	runtime := a.loadParentalRuntimeLocked()
	a.parentalRuntimeMu.Unlock()
	if runtime.SleepTimerAction != sleepActionPoweroff {
		return status, nil
	}
	a.alignSleepTimer(&runtime)
	end, parseErr := time.Parse(time.RFC3339, runtime.SleepTimerEndsAt)
	if parseErr != nil || !end.After(now) {
		return status, nil
	}
	left := int64((end.Sub(now) + time.Second - 1) / time.Second)
	if status.Active && status.RemainingS <= left {
		return status, nil
	}
	endsAt := end.UTC().Format(time.RFC3339)
	return haPoweroffTimerStatus{Active: true, EndsAt: &endsAt, RemainingS: left}, nil
}
