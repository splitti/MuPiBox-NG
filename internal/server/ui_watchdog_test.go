package server

import (
	"testing"
	"time"
)

func TestUIWatchRestartsOnlyAHangingUI(t *testing.T) {
	var w uiWatch
	now := time.Unix(1_000_000, 0)
	tick := func(polls uint64, standby bool) bool {
		now = now.Add(uiWatchInterval)
		return w.tick(polls, standby, now)
	}
	quiet := func(polls uint64, standby bool, ticks int) (restarts int) {
		for range ticks {
			if tick(polls, standby) {
				restarts++
			}
		}
		return restarts
	}
	// A box without a screen never asks: nothing to restart.
	if quiet(0, false, 100) != 0 {
		t.Fatal("restarted a UI that never ran")
	}
	for i := uint64(1); i <= 100; i++ {
		if tick(i, false) {
			t.Fatal("restarted a healthy UI")
		}
	}
	if quiet(100, false, uiSilentTicks-1) != 0 || !tick(100, false) {
		t.Fatal("a hanging UI must be restarted after a minute")
	}
	// Still silent: once is enough.
	if quiet(100, false, 200) != 0 {
		t.Fatal("restarted again without the new UI having asked")
	}
	tick(101, false)
	if quiet(101, false, uiSilentTicks) != 1 {
		t.Fatal("a second hang later on")
	}
	// Right after a restart the next one has to wait.
	tick(102, false)
	if quiet(102, false, uiSilentTicks) != 0 || quiet(102, false, 100) != 1 {
		t.Fatal("restarts must be spaced out")
	}
	// Standby freezes the UI, also for hours; waking up is not a hang.
	now = now.Add(time.Hour)
	tick(103, false)
	if quiet(103, true, 1000) != 0 || quiet(103, false, 100) != 0 {
		t.Fatal("restarted a UI frozen by standby")
	}
}

// "Display off" stops the UI. Its silence is no hang, and the alarm must still
// work right after the display is on again.
func TestUIWatchIgnoresADisplayThatIsOff(t *testing.T) {
	a := &API{}
	var w uiWatch
	now := time.Unix(1_000_000, 0)
	restarts := func(polls uint64, ticks int) (n int) {
		for range ticks {
			now = now.Add(uiWatchInterval)
			if w.tick(polls, a.uiPaused(), now) {
				n++
			}
		}
		return n
	}
	restarts(1, 1)
	a.displaySignal.off = true
	if n := restarts(1, 100); n != 0 {
		t.Fatalf("reported the stopped UI as hanging %d times", n)
	}
	a.displaySignal.off = false
	restarts(2, 1)
	if n := restarts(2, uiSilentTicks); n != 1 {
		t.Fatalf("a UI that hangs after the wake was restarted %d times", n)
	}
}
