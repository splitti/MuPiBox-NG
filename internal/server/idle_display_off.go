package server

import (
	"context"
	"log"
	"slices"
	"time"

	"mupibox/internal/store"
)

// Only power stages can follow display-off in a validated idle sequence.
// Delays are relative to the preceding stage, not to the start of idleness.
func idlePowerStepsAfterOff(steps []store.IdleStep) []store.IdleStep {
	for i, step := range steps {
		if step.Action == "off" {
			return steps[i+1:]
		}
	}
	return nil
}

// While the display signal is off, the Qt service (including its idle timer)
// is stopped. Continue its configured power sequence on the backend, using a
// monotonic clock. A playback change restarts the UI/sequence rather than
// carrying the old sequence's elapsed time or depth into the new one.
func (a *API) watchIdleAfterDisplayOff(ctx context.Context, gen, activity uint64, offAt time.Time, playing bool, display store.DisplaySettings) {
	current := func() bool {
		if ctx.Err() != nil || a.uiActivityGeneration.Load() != activity {
			return false
		}
		a.displaySignal.mu.Lock()
		defer a.displaySignal.mu.Unlock()
		return a.displaySignal.off && !a.displaySignal.waking && a.displaySignal.gen == gen
	}
	samePolicy := func() bool {
		settings, err := a.currentSettings()
		return err == nil && !settings.Display.KeepSignalWhenOff &&
			slices.Equal(settings.Display.IdlePlaying, display.IdlePlaying) &&
			slices.Equal(settings.Display.IdleStopped, display.IdleStopped)
	}
	stillIdle := func() bool { return current() && samePolicy() }
	var steps []store.IdleStep
	if !playing {
		steps = idlePowerStepsAfterOff(display.IdleStopped)
	}
	due := offAt
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if !current() {
				return
			}
			if !samePolicy() || a.idleAudioSessionActive() != playing {
				if current() {
					a.wakeDisplaySignal("idle policy or playback changed")
				}
				return
			}
			if len(steps) == 0 {
				// Keep watching playing -> paused/stopped even if this
				// chain has no remaining power stage.
				continue
			}
			step := steps[0]
			deadline := due.Add(time.Duration(step.AfterSeconds) * time.Second)
			if now.Before(deadline) {
				continue
			}
			due = deadline
			steps = steps[1:]
			if step.Action != "standby" && step.Action != "shutdown" {
				continue
			}
			if err := a.idlePowerIf(step.Action, stillIdle); err != nil {
				log.Printf("display: idle %s after signal off rejected: %v", step.Action, err)
				// A refused standby (e.g. no physical power button) does
				// not suppress a separately configured shutdown stage.
				continue
			}
			// Standby owns any following shutdown timer; shutdown is
			// terminal. Never execute another power stage here.
			return
		}
	}
}
