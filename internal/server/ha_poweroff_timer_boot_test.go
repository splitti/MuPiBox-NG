package server

import (
	"context"
	"testing"
	"time"

	"mupibox/internal/store"
)

// A box switched off by hand while an HA poweroff timer ran keeps the old
// deadline in SQLite. Switching it on again hours later must neither play the
// shutdown sound nor send a power request; the stale deadline is dropped.
func TestHAPoweroffTimerStaleDeadlineAfterColdStartIsDroppedSilently(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	stale := time.Now().UTC().Add(-10 * time.Hour).Format(time.RFC3339)
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: stale, Revision: "evening"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.StartHAPoweroffTimerMonitor(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case request := <-received:
			t.Fatalf("stale deadline sent a power request after boot: %v", request)
		case <-time.After(100 * time.Millisecond):
		}
		state, err := db.LoadPoweroffTimer()
		if err != nil {
			t.Fatal(err)
		}
		if state.EndsAt == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale deadline was not cleared: %+v", state)
		}
	}
	// Give a wrongly spawned firing goroutine the chance to reach the agent.
	select {
	case request := <-received:
		t.Fatalf("stale deadline sent a power request after boot: %v", request)
	case <-time.After(500 * time.Millisecond):
	}
	if a.shutdownSoundPlayed.Load() {
		t.Fatal("the shutdown sound was claimed for a stale deadline")
	}
}

func TestDecideHAPoweroffTimer(t *testing.T) {
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	runningSince := now.Add(-3 * time.Hour)
	for _, tc := range []struct {
		name      string
		end       time.Time
		boot      time.Time
		bootKnown bool
		want      haPoweroffTimerDecision
	}{
		{"future deadline", now.Add(10 * time.Minute), runningSince, true, haPoweroffTimerWait},
		{"due now", now, runningSince, true, haPoweroffTimerFire},
		{"regular tick lateness", now.Add(-2 * time.Second), runningSince, true, haPoweroffTimerFire},
		{"missed during backend restart", now.Add(-90 * time.Second), runningSince, true, haPoweroffTimerFire},
		{"catch-up boundary", now.Add(-haPoweroffTimerCatchUp), runningSince, true, haPoweroffTimerFire},
		{"backend down too long", now.Add(-haPoweroffTimerCatchUp - time.Second), runningSince, true, haPoweroffTimerDiscard},
		{"cold start hours later", now.Add(-10 * time.Hour), now.Add(-40 * time.Second), true, haPoweroffTimerDiscard},
		{"box was off at the deadline", now.Add(-2 * time.Minute), now.Add(-60 * time.Second), true, haPoweroffTimerDiscard},
		{"unknown boot, short miss", now.Add(-2 * time.Minute), time.Time{}, false, haPoweroffTimerFire},
		{"unknown boot, long miss", now.Add(-10 * time.Hour), time.Time{}, false, haPoweroffTimerDiscard},
	} {
		if got := decideHAPoweroffTimer(tc.end, now, tc.boot, tc.bootKnown); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func bootedAt(boot time.Time) func(time.Time) (time.Time, bool) {
	return func(time.Time) (time.Time, bool) { return boot, true }
}

func waitHAPoweroffTimerCleared(t *testing.T, db *store.Store) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		state, err := db.LoadPoweroffTimer()
		if err != nil {
			t.Fatal(err)
		}
		if state.EndsAt == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timer was not cleared: %+v", state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func expectPoweroffRequest(t *testing.T, received <-chan map[string]any) {
	t.Helper()
	select {
	case request := <-received:
		if request["action"] != "power" || request["power_action"] != "poweroff" {
			t.Fatalf("unexpected agent request: %v", request)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no poweroff request reached the system agent")
	}
}

func expectNoAgentRequest(t *testing.T, received <-chan map[string]any) {
	t.Helper()
	select {
	case request := <-received:
		t.Fatalf("unexpected agent request: %v", request)
	case <-time.After(300 * time.Millisecond):
	}
}

// A timer armed before a backend restart keeps counting down and powers the
// box off at its deadline as before.
func TestHAPoweroffTimerFutureDeadlineSurvivesBackendRestart(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC().Truncate(time.Second)
	boot := now.Add(-2 * time.Hour)
	armed := &API{Store: db, Connectivity: agent}
	if _, err := armed.haSetPoweroffTimer(10, now); err != nil {
		t.Fatal(err)
	}
	before, _ := db.LoadPoweroffTimer()

	restarted := &API{Store: db, Connectivity: agent} // new backend process, same boot
	if got := restarted.checkHAPoweroffTimer(now.Add(time.Minute), bootedAt(boot)); got != haPoweroffTimerWait {
		t.Fatalf("future deadline: got %v, want wait", got)
	}
	if after, _ := db.LoadPoweroffTimer(); after != before {
		t.Fatalf("future deadline changed across restart: %+v -> %+v", before, after)
	}
	expectNoAgentRequest(t, received)

	if got := restarted.checkHAPoweroffTimer(now.Add(10*time.Minute+time.Second), bootedAt(boot)); got != haPoweroffTimerFire {
		t.Fatalf("due deadline: got %v, want fire", got)
	}
	expectPoweroffRequest(t, received)
	waitHAPoweroffTimerCleared(t, db)
}

// A deadline that elapsed during a short backend restart in the same boot is
// still owed: the box was running when it should have switched off.
func TestHAPoweroffTimerShortMissDuringBackendRestartIsHonored(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(-90 * time.Second)
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: end.Format(time.RFC3339), Revision: "r"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent}
	if got := a.checkHAPoweroffTimer(now, bootedAt(now.Add(-2*time.Hour))); got != haPoweroffTimerFire {
		t.Fatalf("got %v, want fire", got)
	}
	expectPoweroffRequest(t, received)
	waitHAPoweroffTimerCleared(t, db)
}

// A deadline that passed while the box was off is dropped even when the box
// is switched on again within the catch-up window.
func TestHAPoweroffTimerDeadlineBeforeBootIsDiscarded(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(-2 * time.Minute)
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: end.Format(time.RFC3339), Revision: "r"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent}
	if got := a.checkHAPoweroffTimer(now, bootedAt(now.Add(-time.Minute))); got != haPoweroffTimerDiscard {
		t.Fatalf("got %v, want discard", got)
	}
	if state, _ := db.LoadPoweroffTimer(); state.EndsAt != "" {
		t.Fatalf("stale timer kept: %+v", state)
	}
	if a.haPoweroffTimerFiring || a.shutdownSoundPlayed.Load() {
		t.Fatal("discarding must not start the shutdown sequence")
	}
	expectNoAgentRequest(t, received)
}

// HA may cancel or replace the timer while the shutdown sound plays. The
// firing goroutine re-reads the state and must then skip the poweroff and
// release the sound guard for a later real shutdown.
func TestHAPoweroffTimerCancelOrReplaceWhileFiringSkipsPoweroff(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	a := &API{Store: db, Connectivity: agent}
	now := time.Now().UTC()

	if _, err := a.haSetPoweroffTimer(1, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	fired, _ := db.LoadPoweroffTimer()
	if _, err := a.haSetPoweroffTimer(30, now); err != nil { // replaced meanwhile
		t.Fatal(err)
	}
	replacement, _ := db.LoadPoweroffTimer()
	a.fireHAPoweroffTimer(fired.EndsAt, fired.Revision)
	expectNoAgentRequest(t, received)
	if state, _ := db.LoadPoweroffTimer(); state != replacement {
		t.Fatalf("replacement timer changed: %+v, want %+v", state, replacement)
	}
	if a.shutdownSoundPlayed.Load() {
		t.Fatal("sound guard must be released after a skipped poweroff")
	}

	if _, err := a.haSetPoweroffTimer(1, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	fired, _ = db.LoadPoweroffTimer()
	if _, err := a.haSetPoweroffTimer(0, now); err != nil { // canceled meanwhile
		t.Fatal(err)
	}
	a.fireHAPoweroffTimer(fired.EndsAt, fired.Revision)
	expectNoAgentRequest(t, received)
	if state, _ := db.LoadPoweroffTimer(); state.EndsAt != "" {
		t.Fatalf("canceled timer came back: %+v", state)
	}
}

// A Pi without RTC starts with the clock systemd-timesyncd saved at the
// last sync or shutdown, so an interrupted timer first looks like it is
// still running. Once NTP corrects the clock, the deadline lies before this
// boot and is dropped without shutdown sound or power request.
func TestHAPoweroffTimerWithoutRTCIsDroppedOnceTimeSyncs(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	setAt := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: setAt.Add(30 * time.Minute).Format(time.RFC3339), Revision: "evening"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent}

	restored := setAt.Add(10 * time.Minute) // switched off by hand at 18:10
	if got := a.checkHAPoweroffTimer(restored.Add(20*time.Second), bootedAt(restored)); got != haPoweroffTimerWait {
		t.Fatalf("before the time sync: got %v, want wait", got)
	}
	synced := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC) // real power-on time
	if got := a.checkHAPoweroffTimer(synced.Add(time.Minute), bootedAt(synced)); got != haPoweroffTimerDiscard {
		t.Fatalf("after the time sync: got %v, want discard", got)
	}
	waitHAPoweroffTimerCleared(t, db)
	expectNoAgentRequest(t, received)
	if a.shutdownSoundPlayed.Load() {
		t.Fatal("the shutdown sound was claimed for a deadline from before this boot")
	}
}
