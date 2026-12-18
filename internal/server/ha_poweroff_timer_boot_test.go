package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"mupibox/internal/store"
)

// bootedAs simulates the kernel boot ID of one boot of the box.
func bootedAs(id string) func() (string, error) {
	return func() (string, error) { return id, nil }
}

func noBootID() (string, error) { return "", errors.New("boot ID unavailable") }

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

func expectHAPoweroffTimerInactive(t *testing.T, a *API, now time.Time) {
	t.Helper()
	status, err := a.haPoweroffTimerStatusAt(now)
	if err != nil || status.Active || status.EndsAt != nil || status.RemainingS != 0 {
		t.Fatalf("timer reported as running: %+v %v", status, err)
	}
}

func expectNoShutdownStarted(t *testing.T, a *API) {
	t.Helper()
	if a.haPoweroffTimerFiring || a.shutdownSoundPlayed.Load() {
		t.Fatal("the shutdown sequence was started")
	}
}

func TestDecideHAPoweroffTimer(t *testing.T) {
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		timerBoot   string
		currentBoot string
		end         time.Time
		want        haPoweroffTimerDecision
	}{
		{"future deadline", "boot-a", "boot-a", now.Add(10 * time.Minute), haPoweroffTimerWait},
		{"due now", "boot-a", "boot-a", now, haPoweroffTimerFire},
		{"regular tick lateness", "boot-a", "boot-a", now.Add(-2 * time.Second), haPoweroffTimerFire},
		{"missed during backend restart", "boot-a", "boot-a", now.Add(-90 * time.Second), haPoweroffTimerFire},
		{"catch-up boundary", "boot-a", "boot-a", now.Add(-haPoweroffTimerCatchUp), haPoweroffTimerFire},
		{"backend down too long", "boot-a", "boot-a", now.Add(-haPoweroffTimerCatchUp - time.Second), haPoweroffTimerDiscard},
		{"box restarted, deadline still ahead", "boot-a", "boot-b", now.Add(20 * time.Minute), haPoweroffTimerDiscard},
		{"box restarted, deadline passed", "boot-a", "boot-b", now.Add(-10 * time.Hour), haPoweroffTimerDiscard},
		{"box restarted within catch-up window", "boot-a", "boot-b", now.Add(-time.Minute), haPoweroffTimerDiscard},
		{"stored by older version, still ahead", "", "boot-b", now.Add(20 * time.Minute), haPoweroffTimerDiscard},
		{"stored by older version, due", "", "boot-b", now, haPoweroffTimerDiscard},
		{"stored by older version, boot ID unreadable", "", "", now.Add(20 * time.Minute), haPoweroffTimerDiscard},
		{"boot ID unreadable, still ahead", "boot-a", "", now.Add(20 * time.Minute), haPoweroffTimerWait},
		{"boot ID unreadable, due", "boot-a", "", now, haPoweroffTimerDiscard},
	} {
		got, reason := decideHAPoweroffTimer(tc.timerBoot, tc.currentBoot, tc.end, now)
		if got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		if (got == haPoweroffTimerDiscard) != (reason != "") {
			t.Errorf("%s: reason %q does not match decision %v", tc.name, reason, got)
		}
	}
}

// A box switched off by hand while an HA poweroff timer ran keeps the timer
// in SQLite. Switching it on again must neither play the shutdown sound nor
// send a power request; the real monitor drops the timer of the old boot.
func TestHAPoweroffTimerFromEarlierBootIsDroppedByMonitor(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	stale := time.Now().UTC().Add(-10 * time.Hour).Format(time.RFC3339)
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: stale, Revision: "evening", BootID: "boot-before"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-now")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.StartHAPoweroffTimerMonitor(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case request := <-received:
			t.Fatalf("timer of an earlier boot sent a power request: %v", request)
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
			t.Fatalf("timer of an earlier boot was not cleared: %+v", state)
		}
	}
	// Give a wrongly spawned firing goroutine the chance to reach the agent.
	select {
	case request := <-received:
		t.Fatalf("timer of an earlier boot sent a power request: %v", request)
	case <-time.After(500 * time.Millisecond):
	}
	if a.shutdownSoundPlayed.Load() {
		t.Fatal("the shutdown sound was claimed for a timer of an earlier boot")
	}
}

// A timer armed before a restart of only the backend keeps counting down in
// the same boot and powers the box off at its deadline as before.
func TestHAPoweroffTimerSurvivesBackendRestartInSameBoot(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC().Truncate(time.Second)
	armed := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")}
	if _, err := armed.haSetPoweroffTimer(10, now); err != nil {
		t.Fatal(err)
	}
	before, _ := db.LoadPoweroffTimer()
	if before.BootID != "boot-a" {
		t.Fatalf("timer not bound to its boot: %+v", before)
	}

	restarted := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")} // new backend process, same boot
	status, err := restarted.haPoweroffTimerStatusAt(now.Add(time.Minute))
	if err != nil || !status.Active || status.RemainingS != 540 {
		t.Fatalf("status after backend restart: %+v %v", status, err)
	}
	if got := restarted.checkHAPoweroffTimer(now.Add(time.Minute)); got != haPoweroffTimerWait {
		t.Fatalf("future deadline: got %v, want wait", got)
	}
	if after, _ := db.LoadPoweroffTimer(); after != before {
		t.Fatalf("timer changed across backend restart: %+v -> %+v", before, after)
	}
	expectNoAgentRequest(t, received)

	if got := restarted.checkHAPoweroffTimer(now.Add(10*time.Minute + time.Second)); got != haPoweroffTimerFire {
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
	if err := db.SavePoweroffTimer(store.PoweroffTimerState{EndsAt: end.Format(time.RFC3339), Revision: "r", BootID: "boot-a"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")}
	if got := a.checkHAPoweroffTimer(now); got != haPoweroffTimerFire {
		t.Fatalf("got %v, want fire", got)
	}
	expectPoweroffRequest(t, received)
	waitHAPoweroffTimerCleared(t, db)
}

// Restarting the box ends the timer, also while its deadline still lies
// ahead: /state reports it inactive at once and the monitor drops it
// without shutdown sound or power request.
func TestHAPoweroffTimerEndsWhenTheBoxRestarts(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC().Truncate(time.Second)
	before := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")}
	if _, err := before.haSetPoweroffTimer(60, now); err != nil {
		t.Fatal(err)
	}

	after := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-b")} // the box restarted
	expectHAPoweroffTimerInactive(t, after, now.Add(2*time.Minute))
	if got := after.checkHAPoweroffTimer(now.Add(2 * time.Minute)); got != haPoweroffTimerDiscard {
		t.Fatalf("got %v, want discard", got)
	}
	if state, _ := db.LoadPoweroffTimer(); state != (store.PoweroffTimerState{}) {
		t.Fatalf("timer of the earlier boot kept: %+v", state)
	}
	expectNoShutdownStarted(t, after)
	expectNoAgentRequest(t, received)
	if got := after.checkHAPoweroffTimer(now.Add(time.Hour + time.Minute)); got != haPoweroffTimerWait {
		t.Fatalf("after the original deadline: got %v, want wait (nothing armed)", got)
	}
	expectNoAgentRequest(t, received)
}

// A Pi without RTC that is switched on again without network starts with
// the clock systemd-timesyncd saved before shutdown, so an interrupted timer
// still looks like it is running. The new boot ID ends it immediately; no
// time sync is needed.
func TestHAPoweroffTimerOfflineColdStartWithoutRTCDoesNotPowerOff(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
	setAt := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	evening := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-evening")}
	if _, err := evening.haSetPoweroffTimer(30, setAt); err != nil {
		t.Fatal(err)
	}

	// Switched off by hand at 18:10, switched on the next morning offline:
	// the clock is restored to 18:10 and stays there without NTP.
	restored := setAt.Add(10 * time.Minute)
	morning := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-morning")}
	expectHAPoweroffTimerInactive(t, morning, restored.Add(20*time.Second))
	if got := morning.checkHAPoweroffTimer(restored.Add(20 * time.Second)); got != haPoweroffTimerDiscard {
		t.Fatalf("first monitor step: got %v, want discard", got)
	}
	waitHAPoweroffTimerCleared(t, db)
	// The restored clock reaches the old deadline 20 minutes later.
	for _, at := range []time.Duration{20 * time.Minute, 21 * time.Minute, 40 * time.Minute} {
		if got := morning.checkHAPoweroffTimer(restored.Add(at)); got != haPoweroffTimerWait {
			t.Fatalf("at +%s: got %v, want wait", at, got)
		}
	}
	expectNoShutdownStarted(t, morning)
	expectNoAgentRequest(t, received)
}

// Entries written by a version without boot binding carry no boot ID (see
// the store test for the exact stored JSON). They are reported inactive and
// dropped without powering off, whether their deadline is due or ahead.
func TestHAPoweroffTimerEntryWithoutBootIDNeverPowersOff(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		name string
		end  time.Time
	}{
		{"deadline still ahead", now.Add(20 * time.Minute)},
		{"deadline due", now.Add(-30 * time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			legacy := store.PoweroffTimerState{EndsAt: tc.end.Format(time.RFC3339), Revision: "0123456789abcdef0123456789abcdef"}
			if err := db.SavePoweroffTimer(legacy); err != nil {
				t.Fatal(err)
			}
			agent, received := fakeSystemAgent(t, map[string]any{"ok": true})
			a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-now")}
			expectHAPoweroffTimerInactive(t, a, now)
			if got := a.checkHAPoweroffTimer(now); got != haPoweroffTimerDiscard {
				t.Fatalf("got %v, want discard", got)
			}
			waitHAPoweroffTimerCleared(t, db)
			expectNoShutdownStarted(t, a)
			expectNoAgentRequest(t, received)
		})
	}
}

// Without a boot ID a new timer could never run, so it is refused and
// nothing is stored. Canceling a timer needs no boot ID.
func TestHAPoweroffTimerWithoutBootIDIsRefusedButCancelWorks(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, _ := fakeSystemAgent(t, map[string]any{"ok": true})
	now := time.Now().UTC()
	armed := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")}
	if _, err := armed.haSetPoweroffTimer(30, now); err != nil {
		t.Fatal(err)
	}
	broken := &API{Store: db, Connectivity: agent, haBootID: noBootID}
	before, _ := db.LoadPoweroffTimer()
	if _, err := broken.haSetPoweroffTimer(45, now); err == nil {
		t.Fatal("timer accepted without a boot ID")
	}
	if after, _ := db.LoadPoweroffTimer(); after != before {
		t.Fatalf("refused timer changed the stored one: %+v -> %+v", before, after)
	}
	if _, err := broken.haSetPoweroffTimer(0, now); err != nil {
		t.Fatalf("cancel without boot ID: %v", err)
	}
	if state, _ := db.LoadPoweroffTimer(); state != (store.PoweroffTimerState{}) {
		t.Fatalf("cancel did not clear the timer: %+v", state)
	}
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
	a := &API{Store: db, Connectivity: agent, haBootID: bootedAs("boot-a")}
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
