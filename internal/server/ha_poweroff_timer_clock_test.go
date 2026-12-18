package server

import (
	"errors"
	"testing"
	"time"

	"mupibox/internal/store"
)

// simClock is one boot of a Pi without RTC: the boot clock always runs,
// the wall clock runs with it and jumps when it is set (the first NTP sync,
// or a manual correction).
type simClock struct {
	boot time.Duration
	wall time.Time
}

func newSimClock(wall time.Time) *simClock { return &simClock{boot: 40 * time.Second, wall: wall} }

func (c *simClock) advance(d time.Duration) { c.boot += d; c.wall = c.wall.Add(d) }

func (c *simClock) setWall(t time.Time) { c.wall = t }

func (c *simClock) read(time.Time) (time.Duration, error) { return c.boot, nil }

func unreadableBootClock(time.Time) (time.Duration, error) {
	return 0, errors.New("CLOCK_BOOTTIME unavailable")
}

// runTimerUntil steps the monitor every 2 s of boot time, like its ticker,
// and returns the boot time of the first step that fired (or -1).
func runTimerUntil(t *testing.T, a *API, c *simClock, limit time.Duration, jumps map[time.Duration]time.Duration) time.Duration {
	t.Helper()
	start := c.boot
	for c.boot-start <= limit {
		if jump, ok := jumps[c.boot-start]; ok {
			c.setWall(c.wall.Add(jump))
		}
		switch a.checkHAPoweroffTimer(c.wall) {
		case haPoweroffTimerFire:
			return c.boot - start
		case haPoweroffTimerDiscard:
			t.Fatalf("timer discarded at +%s", c.boot-start)
		}
		c.advance(2 * time.Second)
	}
	return -1
}

// Setting the wall clock while a timer runs -- the first NTP sync after a
// cold start without RTC, small or large, forward or backward -- neither
// shortens nor extends it. The countdown runs on the boot clock.
func TestHAPoweroffTimerIgnoresWallClockJumps(t *testing.T) {
	restored := time.Date(2026, 12, 16, 18, 10, 0, 0, time.UTC) // fake-hwclock: last saved time
	for _, tc := range []struct {
		name string
		jump time.Duration
		at   time.Duration
	}{
		{"offline boot, no sync", 0, 0},
		{"first NTP sync, small forward jump", 3 * time.Minute, 4 * time.Minute},
		{"first NTP sync, large forward jump", 14 * time.Hour, time.Minute},
		{"jump just past the deadline", 9*time.Minute + 10*time.Second, time.Minute},
		{"backward jump", -2 * time.Hour, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
			c := newSimClock(restored)
			a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: c.read}
			if _, err := a.haSetPoweroffTimer(10, c.wall); err != nil {
				t.Fatal(err)
			}
			var jumps map[time.Duration]time.Duration
			if tc.jump != 0 {
				jumps = map[time.Duration]time.Duration{tc.at: tc.jump}
			}
			firedAt := runTimerUntil(t, a, c, 11*time.Minute, jumps)
			if firedAt != 10*time.Minute {
				t.Fatalf("fired at +%s, want +10m0s", firedAt)
			}
			expectPoweroffRequest(t, received)
			waitHAPoweroffTimerCleared(t, db)
		})
	}
}

// After the wall clock was set, /state reports the countdown of the boot
// clock and the deadline it actually reaches in the new wall time. The
// fields and their format are unchanged.
func TestHAPoweroffTimerStateFollowsWallClockCorrection(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, _ := fakeSystemAgent(t, map[string]any{"ok": true})
	c := newSimClock(time.Date(2026, 12, 16, 18, 10, 0, 0, time.UTC))
	a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: c.read}
	set, err := a.haSetPoweroffTimer(30, c.wall)
	if err != nil {
		t.Fatal(err)
	}
	if *set.EndsAt != "2026-12-16T18:40:00Z" || set.RemainingS != 1800 {
		t.Fatalf("set: %+v", set)
	}
	c.advance(time.Second)
	if s, _ := a.haPoweroffTimerStatusAt(c.wall); *s.EndsAt != "2026-12-16T18:40:00Z" || s.RemainingS != 1799 {
		t.Fatalf("without a jump the stored deadline is reported: %+v", s)
	}
	c.advance(4 * time.Minute)
	c.setWall(time.Date(2026, 12, 17, 7, 30, 0, 0, time.UTC)) // first NTP sync
	s, err := a.haPoweroffTimerStatusAt(c.wall)
	if err != nil || !s.Active || s.RemainingS != 1800-241 {
		t.Fatalf("after the sync: %+v %v", s, err)
	}
	if want := c.wall.Add(time.Duration(s.RemainingS) * time.Second).Format(time.RFC3339); *s.EndsAt != want {
		t.Fatalf("ends_at=%s, want %s", *s.EndsAt, want)
	}
	if stored, _ := db.LoadPoweroffTimer(); stored.EndsAt != "2026-12-16T18:40:00Z" {
		t.Fatalf("reading /state must not write: %+v", stored)
	}
}

// Without a monotonic time source a timer could never be counted down
// reliably: it is refused, and an armed timer whose boot clock cannot be
// read later never fires (it is kept, in case the read recovers).
func TestHAPoweroffTimerWithoutBootClock(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	broken := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: unreadableBootClock}
	if _, err := broken.haSetPoweroffTimer(30, now); err == nil {
		t.Fatal("timer accepted without a boot clock")
	}
	if state, _ := db.LoadPoweroffTimer(); state != (store.PoweroffTimerState{}) {
		t.Fatalf("refused timer stored: %+v", state)
	}

	armed := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: bootClockFrom(now)}
	if _, err := armed.haSetPoweroffTimer(1, now); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.LoadPoweroffTimer()
	for _, at := range []time.Duration{time.Minute, 2 * time.Minute, time.Hour} {
		if got := broken.checkHAPoweroffTimer(now.Add(at)); got != haPoweroffTimerWait {
			t.Fatalf("at +%s: got %v, want wait", at, got)
		}
	}
	if after, _ := db.LoadPoweroffTimer(); after != stored {
		t.Fatalf("timer changed: %+v -> %+v", stored, after)
	}
	expectNoShutdownStarted(t, broken)
	expectNoAgentRequest(t, received)
}

// An entry with boot binding but without boot-clock deadline (written by an
// earlier build of the boot binding) is reported inactive and dropped
// without powering off.
func TestHAPoweroffTimerEntryWithoutBootClockNeverPowersOff(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	entry := store.PoweroffTimerState{EndsAt: now.Add(-time.Second).Format(time.RFC3339), Revision: "r", BootID: "boot-a"}
	if err := db.SavePoweroffTimer(entry); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: bootClockFrom(now)}
	expectHAPoweroffTimerInactive(t, a, now)
	if got := a.checkHAPoweroffTimer(now); got != haPoweroffTimerDiscard {
		t.Fatalf("got %v, want discard", got)
	}
	waitHAPoweroffTimerCleared(t, db)
	expectNoShutdownStarted(t, a)
	expectNoAgentRequest(t, received)
}

// A backend that crashes and restarts in the same boot keeps counting on
// the same boot clock; the timer fires on time even if the wall clock was
// set while the backend was down.
func TestHAPoweroffTimerBackendCrashAcrossClockSync(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	c := newSimClock(time.Date(2026, 12, 16, 18, 10, 0, 0, time.UTC))
	first := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: c.read}
	if _, err := first.haSetPoweroffTimer(5, c.wall); err != nil {
		t.Fatal(err)
	}
	c.advance(2 * time.Minute) // the backend crashes here
	c.advance(30 * time.Second)
	c.setWall(c.wall.Add(13 * time.Hour)) // NTP sync while it is down
	restarted := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a"), haBootClock: c.read}
	if firedAt := runTimerUntil(t, restarted, c, 3*time.Minute, nil); firedAt != 2*time.Minute+30*time.Second {
		t.Fatalf("fired %s after the restart, want 2m30s", firedAt)
	}
	expectPoweroffRequest(t, received)
	waitHAPoweroffTimerCleared(t, db)
}
