package server

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestIdlePowerStepsAfterDisplayOff(t *testing.T) {
	steps := []store.IdleStep{
		{AfterSeconds: 300, Action: "dim"}, {AfterSeconds: 180, Action: "off"},
		{AfterSeconds: 180, Action: "standby"}, {AfterSeconds: 180, Action: "shutdown"},
	}
	if got := idlePowerStepsAfterOff(steps); !reflect.DeepEqual(got, steps[2:]) {
		t.Fatalf("remaining relative delays: %v", got)
	}
	if got := idlePowerStepsAfterOff([]store.IdleStep{{AfterSeconds: 60, Action: "shutdown"}}); len(got) != 0 {
		t.Fatalf("no off handoff: %v", got)
	}
}

func TestIdleDisplayOffContinuesToStandbyWithoutQt(t *testing.T) {
	a, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Display.KeepSignalWhenOff = false
		s.Display.IdleStepsConfigured = true
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "off"}, {AfterSeconds: 180, Action: "standby"}}
	})
	a.displaySignal.off = true
	a.displaySignal.gen = 1
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a.watchIdleAfterDisplayOff(ctx, 1, 0, time.Now().Add(-181*time.Second), false, a.standbySettings().Display)
	if !a.StandbyActive() {
		t.Fatal("standby must execute even with Qt stopped")
	}
	_ = a.ExitStandby("test")
}

func TestIdleDisplayOffCancelsAfterActivity(t *testing.T) {
	a, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Display.IdleStepsConfigured = true
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "off"}, {AfterSeconds: 180, Action: "standby"}}
	})
	a.displaySignal.off = true
	a.displaySignal.gen = 1
	a.uiActivityGeneration.Add(1)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a.watchIdleAfterDisplayOff(ctx, 1, 0, time.Now().Add(-181*time.Second), false, a.standbySettings().Display)
	if a.StandbyActive() {
		t.Fatal("activity must invalidate the old idle timer")
	}
}

func TestIdleDisplayOffDoesNotCarryPlayingDepthIntoStoppedChain(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	settings := a.standbySettings()
	settings.Display.IdleStepsConfigured = true
	settings.Display.IdlePlaying = []store.IdleStep{{AfterSeconds: 180, Action: "off"}}
	settings.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "off"}, {AfterSeconds: 180, Action: "standby"}}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	// The UI switched off in playing mode. Playback is now stopped.
	// Recreate Qt so the stopped sequence starts at depth zero.
	a.displaySignal.off = true
	a.displaySignal.gen = 1
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a.watchIdleAfterDisplayOff(ctx, 1, 0, time.Now().Add(-time.Hour), true, settings.Display)
	got := agentActions(requests, 50*time.Millisecond)
	if !reflect.DeepEqual(got, []string{"display-signal on", "display-backlight"}) || a.StandbyActive() || a.displaySignalOff() {
		t.Fatalf("stopped transition must restart UI without premature standby: %v", got)
	}
}

func TestIdleDisplayOffContinuesToShutdownWithoutQt(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	settings := a.standbySettings()
	settings.Audio.ShutdownSoundEnabled = false
	settings.Display.IdleStepsConfigured = true
	settings.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "off"}, {AfterSeconds: 180, Action: "shutdown"}}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a.displaySignal.off = true
	a.displaySignal.gen = 1
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a.watchIdleAfterDisplayOff(ctx, 1, 0, time.Now().Add(-181*time.Second), false, settings.Display)
	select {
	case request := <-requests:
		if request["action"] != "power" || request["power_action"] != "poweroff" {
			t.Fatalf("unexpected agent request: %v", request)
		}
	default:
		t.Fatal("configured shutdown was not requested from the fake agent")
	}
}

func TestIdleShutdownGuardCancelsBeforePowerRequest(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	if err := a.idleShutdownIf(false, func() bool { return false }); err == nil {
		t.Fatal("stale idle shutdown must be rejected")
	}
	select {
	case request := <-requests:
		t.Fatalf("cancelled shutdown sent an agent request: %v", request)
	default:
	}
}
