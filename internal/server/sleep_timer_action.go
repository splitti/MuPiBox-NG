package server

import (
	"log"
	"time"

	"mupibox/internal/store"
)

// What the sleep timer does at its end. Every action stops playback and locks
// it until the configured release; standby and poweroff come on top.
const (
	sleepActionStop     = "stop"
	sleepActionStandby  = "standby"
	sleepActionPoweroff = "poweroff"
)

// sleepTimerFadeSeconds is the fade before the sleep timer ends.
const sleepTimerFadeSeconds = 30

// standbyWakeSources lists what can really end a standby on this box. Both
// ways are configured by the admin and checked as running, so a box is never
// sent into a standby nobody can end. RFID cards do not wake the box: add them
// here once a card does.
func (a *API) standbyWakeSources(settings store.BoxSettings) []string {
	var sources []string
	if settings.Power.StandbyEnabled {
		for _, device := range listInputDevices() {
			if device.isPowerButton() {
				sources = append(sources, "power_button")
				break
			}
		}
	}
	a.rotaryMu.Lock()
	knob := a.rotaryPressManager != nil
	a.rotaryMu.Unlock()
	if knob && settings.Rotary.Enabled && settings.Rotary.PressPin != 0 && settings.Rotary.PressAction == "standby" {
		sources = append(sources, "rotary_button")
	}
	return sources
}

// sleepTimerActions lists the actions this box can carry out right now.
func (a *API) sleepTimerActions() []string {
	actions := []string{sleepActionStop}
	if len(a.standbyWakeSources(a.standbySettings())) > 0 {
		actions = append(actions, sleepActionStandby)
	}
	if a.Connectivity != nil {
		actions = append(actions, sleepActionPoweroff)
	}
	return actions
}

func (a *API) sleepTimerActionAvailable(action string) bool {
	for _, possible := range a.sleepTimerActions() {
		if action == possible {
			return true
		}
	}
	return false
}

// preselectedSleepAction is the action the display offers first.
func (a *API) preselectedSleepAction(c store.TouchSleepConfig) string {
	for _, action := range []string{c.LastAction, c.DefaultAction} {
		if action != "" && (action != c.LastAction || c.RememberAction) && a.sleepTimerActionAvailable(action) {
			return action
		}
	}
	return sleepActionStop
}

// bindSleepTimer ties a new timer to this boot and its monotonic clock, like
// the Home Assistant power-off timer. ends must be the stored deadline.
func (a *API) bindSleepTimer(r *store.ParentalRuntimeState, ends time.Time, policy store.SleepReleaseSettings, action string) error {
	bootID, err := a.currentHABootID()
	if err != nil {
		return err
	}
	wall := time.Now()
	bootNow, err := a.haBootClockAt(wall)
	if err != nil {
		return err
	}
	if action != sleepActionStop {
		r.SleepTimerAction = action
	}
	r.SleepTimerBootID = bootID
	r.SleepTimerBootClockEndNs = int64(bootNow + ends.Sub(wall))
	r.SleepTimerRelease = &policy
	r.SleepTimerBoundTo = r.SleepTimerEndsAt
	return nil
}

// alignSleepTimer corrects the stored wall-clock times after the clock was
// set (the first NTP sync on a Pi without RTC), so that every reader sees the
// time that is really left. After a restart of the box the binding no longer
// matches and the wall clock counts, as before.
func (a *API) alignSleepTimer(r *store.ParentalRuntimeState) bool {
	if r.SleepTimerBootClockEndNs <= 0 || r.SleepTimerBootID == "" {
		return false
	}
	ends, err := time.Parse(time.RFC3339, r.SleepTimerEndsAt)
	if err != nil {
		return false
	}
	if bootID, err := a.currentHABootID(); err != nil || bootID != r.SleepTimerBootID {
		return false
	}
	wall := time.Now()
	bootNow, err := a.haBootClockAt(wall)
	if err != nil {
		return false
	}
	actual := wall.Add(time.Duration(r.SleepTimerBootClockEndNs) - bootNow)
	if off := actual.Sub(ends); off <= haEndsAtTolerance && off >= -haEndsAtTolerance {
		return false
	}
	r.SleepTimerEndsAt = actual.Format(time.RFC3339)
	r.SleepTimerBoundTo = r.SleepTimerEndsAt
	if r.SleepReleaseAt != "" && r.SleepTimerRelease != nil {
		// No resolvable time leaves the lock to the parents.
		r.SleepReleaseAt = ""
		if release := parentalSleepReleaseAt(*r.SleepTimerRelease, actual); !release.IsZero() {
			r.SleepReleaseAt = release.Format(time.RFC3339)
		}
	}
	return true
}

// sleepTimerFade is the length of the fade before the sleep timer ends.
func (a *API) sleepTimerFade() int64 {
	if c, err := a.Store.LoadTouchSleepConfig(); err == nil && c.NoFade {
		return 0
	}
	return sleepTimerFadeSeconds
}

// takeSleepTimerAction returns the action that is due now, at most once: it
// is removed from the stored state before anything happens. The timer itself
// stays and stops playback as usual.
func (a *API) takeSleepTimerAction(now time.Time) (action string, gen uint64) {
	a.parentalRuntimeMu.Lock()
	armed := a.loadParentalRuntimeLocked().SleepTimerAction != ""
	a.parentalRuntimeMu.Unlock()
	if !armed {
		return "", 0
	}
	a.timerPowerMu.Lock()
	defer a.timerPowerMu.Unlock()
	a.parentalRuntimeMu.Lock()
	r := a.loadParentalRuntimeLocked()
	a.parentalRuntimeMu.Unlock()
	if r.SleepTimerAction == "" {
		return "", 0
	}
	bootID, _ := a.currentHABootID()
	bootNow, clockErr := a.haBootClockAt(now)
	// The wall-clock deadline may be up to the tolerance ahead of the boot
	// clock. Decide that much earlier, or the timer ends without its action.
	decision, reason := decideHAPoweroffTimer(r.SleepTimerBootID, bootID, time.Duration(r.SleepTimerBootClockEndNs), bootNow+haEndsAtTolerance, clockErr == nil)
	if decision == haPoweroffTimerWait {
		return "", 0
	}
	a.mutateParentalRuntime(true, func(current *store.ParentalRuntimeState) {
		action, current.SleepTimerAction = current.SleepTimerAction, ""
		if decision != haPoweroffTimerFire {
			return
		}
		// The countdown is over now, on both clocks. Moving only one of them
		// would make alignSleepTimer start it again.
		current.SleepTimerBootClockEndNs = min(current.SleepTimerBootClockEndNs, int64(bootNow))
		if ends, err := time.Parse(time.RFC3339, current.SleepTimerEndsAt); err == nil && ends.After(now) {
			current.SleepTimerEndsAt = now.Format(time.RFC3339)
			current.SleepTimerBoundTo = current.SleepTimerEndsAt
		}
	})
	if decision == haPoweroffTimerDiscard {
		log.Printf("sleep timer: only stopping playback, no %s, because %s", action, reason)
		return "", 0
	}
	a.sleepPoweroffFiring.Store(action == sleepActionPoweroff)
	return action, a.sleepPoweroffGen
}

// runSleepTimerAction carries out a due action after playback was stopped.
func (a *API) runSleepTimerAction(action string, gen uint64) {
	// A parent who lifted the lock wants the box to stay on.
	locked := func() bool { return a.parentalStatusAt(time.Now()).Locked }
	if action != "" && a.alarmRinging() {
		log.Printf("sleep timer: an alarm is ringing, no %s", action)
		a.sleepPoweroffFiring.Store(false)
		return
	}
	if action == sleepActionPoweroff && a.alarmHoldsPower(time.Now()) {
		log.Printf("sleep timer: an alarm is due, standby instead of switching off")
		a.sleepPoweroffFiring.Store(false)
		action = sleepActionStandby
	}
	switch action {
	case sleepActionStandby:
		if !locked() || a.StandbyActive() {
			return
		}
		if len(a.standbyWakeSources(a.standbySettings())) == 0 {
			log.Printf("sleep timer: no standby, nothing could wake the box")
			return
		}
		if err := a.EnterStandby("sleep timer"); err != nil {
			log.Printf("sleep timer: standby incomplete: %v", err)
		}
	case sleepActionPoweroff:
		defer a.sleepPoweroffFiring.Store(false)
		// Silent in standby, like the idle shutdown.
		err := a.timerPoweroff(!a.StandbyActive(), func() bool { return gen == a.sleepPoweroffGen && locked() })
		if err != nil {
			log.Printf("sleep timer: not switched off: %v", err)
		}
	}
}
