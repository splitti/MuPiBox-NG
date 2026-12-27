package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

// powerAgent stands in for the system agent and counts power-off requests.
// Nothing is ever switched off.
type powerAgent struct {
	manager *connectivity.Manager
	count   atomic.Int32
	refuse  atomic.Bool
}

func newPowerAgent(t *testing.T) *powerAgent {
	t.Helper()
	agent := &powerAgent{manager: &connectivity.Manager{AgentSocket: filepath.Join(t.TempDir(), "agent.sock")}}
	listener, err := net.Listen("unix", agent.manager.AgentSocket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			var request map[string]any
			_ = json.NewDecoder(connection).Decode(&request)
			ok := true
			if request["action"] == "power" {
				agent.count.Add(1)
				ok = !agent.refuse.Load()
			}
			_ = json.NewEncoder(connection).Encode(map[string]any{"ok": ok})
			connection.Close()
		}
	}()
	return agent
}

// bootTimer is a CLOCK_BOOTTIME that tests can move ahead, as if that much
// time had passed, while time.Now() stays real.
type bootTimer struct{ ahead atomic.Int64 }

var bootTimerStart = time.Now()

func (b *bootTimer) read(time.Time) (time.Duration, error) {
	return time.Hour + time.Since(bootTimerStart) + time.Duration(b.ahead.Load()), nil
}

func (b *bootTimer) pass(d time.Duration) { b.ahead.Add(int64(d)) }

type sleepBox struct {
	*API
	agent *powerAgent
	clock *bootTimer
}

func newSleepBox(t *testing.T, mutate func(*store.BoxSettings)) *sleepBox {
	t.Helper()
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.ParentalControl.Enabled = true
		s.Audio.ShutdownSoundEnabled = false
		if mutate != nil {
			mutate(s)
		}
	})
	agent, clock := newPowerAgent(t), &bootTimer{}
	api.Connectivity, api.haBootID, api.haBootClock = agent.manager, bootedAs("boot-a"), clock.read
	if err := api.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return &sleepBox{API: api, agent: agent, clock: clock}
}

func (b *sleepBox) start(t *testing.T, minutes int, action string) {
	t.Helper()
	if err := b.changeParentalSleepTimer("sleep_timer", minutes, nil, action, time.Now(), false); err != nil {
		t.Fatal(err)
	}
}

// step does what one step of the monitor does with a due sleep timer.
func (b *sleepBox) step() string {
	action, gen := b.takeSleepTimerAction(time.Now())
	b.normalizeParentalRuntimeNow(time.Now())
	b.runSleepTimerAction(action, gen)
	return action
}

// stepHA runs the Home Assistant timer's monitor step to its end.
func (b *sleepBox) stepHA(t *testing.T) haPoweroffTimerDecision {
	t.Helper()
	decision := b.checkHAPoweroffTimer(time.Now())
	waitUntil(t, "the Home Assistant timer to finish", func() bool {
		b.haPoweroffTimerMu.Lock()
		defer b.haPoweroffTimerMu.Unlock()
		return !b.haPoweroffTimerFiring
	})
	return decision
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (b *sleepBox) expect(t *testing.T, poweroffs int32, locked bool) {
	t.Helper()
	if got := b.agent.count.Load(); got != poweroffs {
		t.Fatalf("%d power-off requests, want %d", got, poweroffs)
	}
	if got := b.parentalStatusAt(time.Now()); got.Locked != locked {
		t.Fatalf("locked=%v (%s), want %v", got.Locked, got.Reason, locked)
	}
}

// nothingLeft makes sure that no timer switches the box off later.
func (b *sleepBox) nothingLeft(t *testing.T) {
	t.Helper()
	before := b.agent.count.Load()
	for _, d := range []time.Duration{0, time.Minute, 30 * time.Minute, 2 * time.Hour, 12 * time.Hour} {
		b.clock.pass(d)
		b.step()
		b.stepHA(t)
	}
	if got := b.agent.count.Load(); got != before {
		t.Fatalf("%d later power-off requests", got-before)
	}
	if state, _ := b.Store.LoadPoweroffTimer(); state.EndsAt != "" {
		t.Fatalf("the Home Assistant timer is still stored: %+v", state)
	}
}

func (b *sleepBox) display(body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/api/parental-control/touch-sleep", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	b.Handler().ServeHTTP(w, r)
	return w
}

// blockingShutdownSound replaces mpv by a script that plays until the
// returned function is called, and counts the sounds.
func blockingShutdownSound(t *testing.T, b *sleepBox) (playing func() int, finish func()) {
	t.Helper()
	dir := t.TempDir()
	// The folder goes right after finish(). A script that looks too late would
	// otherwise wait for ever and outlive the test.
	script := "#!/bin/sh\necho x >> '" + dir + "/played'\nwhile [ -d '" + dir + "' ] && [ ! -e '" + dir + "/finish' ]; do sleep 0.01; done\n"
	if err := os.WriteFile(filepath.Join(dir, "mpv"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldDir := systemSoundDir
	systemSoundDir = dir
	t.Cleanup(func() { systemSoundDir = oldDir })
	if err := os.WriteFile(filepath.Join(dir, defaultShutdownSoundID+".wav"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := b.standbySettings()
	settings.Audio.ShutdownSoundID = defaultShutdownSoundID
	settings.Audio.ShutdownSoundEnabled = true
	if err := b.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	finish = func() { _ = os.WriteFile(filepath.Join(dir, "finish"), nil, 0o644) }
	t.Cleanup(finish)
	return func() int {
		raw, _ := os.ReadFile(filepath.Join(dir, "played"))
		return strings.Count(string(raw), "x")
	}, finish
}

func TestSleepTimerActionsAtTheEnd(t *testing.T) {
	for _, tc := range []struct {
		action    string
		poweroffs int32
		standby   bool
	}{{"", 0, false}, {"stop", 0, false}, {"standby", 0, true}, {"poweroff", 1, false}} {
		t.Run("action "+tc.action, func(t *testing.T) {
			b := newSleepBox(t, nil)
			b.start(t, 30, tc.action)
			status := b.parentalStatusAt(time.Now())
			want := tc.action
			if want == "" {
				want = "stop"
			}
			if status.SleepTimerAction != want || status.SleepTimerRemaining < 1790 || status.SleepTimerRemaining > 1800 {
				t.Fatalf("status %+v", status)
			}
			if shown := status.PoweroffTimerRemaining > 0; shown != (tc.action == "poweroff") {
				t.Fatalf("power-off shown: %v", shown)
			}
			b.clock.pass(29 * time.Minute)
			if b.step() != "" {
				t.Fatal("ran a minute early")
			}
			b.expect(t, 0, false)
			b.clock.pass(time.Minute)
			b.step()
			b.expect(t, tc.poweroffs, true)
			if b.StandbyActive() != tc.standby {
				t.Fatalf("standby=%v", b.StandbyActive())
			}
			if b.step() != "" {
				t.Fatal("the action ran twice")
			}
			b.nothingLeft(t)
		})
	}
}

// The monitor may act up to two seconds before the deadline on the boot
// clock. The times it stores then must not look like a countdown that still
// runs, or the lock is missing and the action is dropped.
func TestSleepTimerActionShortlyBeforeTheDeadline(t *testing.T) {
	for early := 100 * time.Millisecond; early < haEndsAtTolerance; early += 300 * time.Millisecond {
		t.Run(early.String(), func(t *testing.T) {
			b := newSleepBox(t, nil)
			b.start(t, 30, "poweroff")
			left := b.sleepDeadline(t)
			b.clock.pass(left - early)
			if b.step() != "poweroff" {
				t.Fatal("not due")
			}
			b.expect(t, 1, true)
			b.nothingLeft(t)
		})
	}
}

// sleepDeadline is the time left on the boot clock.
func (b *sleepBox) sleepDeadline(t *testing.T) time.Duration {
	t.Helper()
	now, err := b.clock.read(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return time.Duration(b.parentalRuntimeSnapshot().SleepTimerBootClockEndNs) - now
}

// The earlier deadline wins, and the power-off it causes ends the other
// timer's power-off too.
func TestEarlierOfTwoPoweroffTimersWins(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sleep, ha int
	}{{"Home Assistant first", 60, 30}, {"sleep timer first", 30, 60}} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSleepBox(t, nil)
			b.start(t, tc.sleep, "poweroff")
			if _, err := b.haSetPoweroffTimer(tc.ha, time.Now()); err != nil {
				t.Fatal(err)
			}
			if left := b.parentalStatusAt(time.Now()).PoweroffTimerRemaining; left < 1790 || left > 1800 {
				t.Fatalf("the display shows %d s, want the earlier deadline", left)
			}
			if timer, _ := b.nextTimerPoweroffAt(time.Now()); timer.RemainingS < 1790 || timer.RemainingS > 1800 {
				t.Fatalf("Home Assistant sees %+v, want the earlier deadline", timer)
			}
			b.clock.pass(30*time.Minute + time.Second)
			b.step()
			b.stepHA(t)
			b.expect(t, 1, tc.sleep == 30)
			b.nothingLeft(t)
		})
	}
}

func TestBothPoweroffTimersDueAtOnceGiveOneSoundAndOneRequest(t *testing.T) {
	b := newSleepBox(t, nil)
	sounds, finish := blockingShutdownSound(t, b)
	b.start(t, 30, "poweroff")
	if _, err := b.haSetPoweroffTimer(30, time.Now()); err != nil {
		t.Fatal(err)
	}
	b.clock.pass(30*time.Minute + time.Second)
	var both sync.WaitGroup
	both.Add(1)
	if decision := b.checkHAPoweroffTimer(time.Now()); decision != haPoweroffTimerFire {
		t.Fatalf("decision %v", decision)
	}
	go func() { defer both.Done(); b.step() }()
	waitUntil(t, "the sound", func() bool { return sounds() > 0 })
	finish()
	both.Wait()
	b.stepHA(t)
	if sounds() != 1 {
		t.Fatalf("%d shutdown sounds", sounds())
	}
	b.expect(t, 1, true)
	b.nothingLeft(t)
}

func TestNewSleepTimerReplacesTheOldOneWithItsAction(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 30, "poweroff")
	b.start(t, 60, "stop")
	b.clock.pass(31 * time.Minute)
	b.step()
	b.expect(t, 0, false)
	b.clock.pass(30 * time.Minute)
	b.step()
	b.expect(t, 0, true)
	b.nothingLeft(t)
}

// Every cancel ends every timer-driven power-off. Only Home Assistant leaves
// the sleep timer's stop and lock in place.
func TestCancelEndsEveryTimedPoweroff(t *testing.T) {
	display := func(t *testing.T, b *sleepBox) {
		if w := b.display(`{"minutes":0}`); w.Code != 200 {
			t.Fatalf("cancel: %d %s", w.Code, w.Body)
		}
	}
	admin := func(t *testing.T, b *sleepBox) {
		if err := b.changeParentalSleepTimer("cancel_sleep_timer", 0, nil, "", time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	homeAssistant := func(t *testing.T, b *sleepBox) {
		status, err := b.haSetPoweroffTimer(0, time.Now())
		if err != nil || status.Active {
			t.Fatalf("%+v %v", status, err)
		}
	}
	for _, tc := range []struct {
		name   string
		cancel func(*testing.T, *sleepBox)
		locks  bool // the sleep timer still stops and locks
	}{{"display", display, false}, {"admin", admin, false}, {"home assistant", homeAssistant, true}} {
		t.Run(tc.name+" while counting down", func(t *testing.T) {
			b := newSleepBox(t, nil)
			b.start(t, 30, "poweroff")
			if _, err := b.haSetPoweroffTimer(40, time.Now()); err != nil {
				t.Fatal(err)
			}
			tc.cancel(t, b)
			if status := b.parentalStatusAt(time.Now()); status.PoweroffTimerRemaining != 0 || (status.SleepTimerRemaining > 0) != tc.locks {
				t.Fatalf("after the cancel: %+v", status)
			}
			b.clock.pass(31 * time.Minute)
			b.step()
			b.stepHA(t)
			b.expect(t, 0, tc.locks)
			b.nothingLeft(t)
		})
		for _, source := range []string{"sleep timer", "home assistant timer"} {
			t.Run(tc.name+" during the sound of the "+source, func(t *testing.T) {
				b := newSleepBox(t, nil)
				sounds, finish := blockingShutdownSound(t, b)
				var fired sync.WaitGroup
				fired.Add(1)
				if source == "sleep timer" {
					b.start(t, 30, "poweroff")
					b.clock.pass(30 * time.Minute)
					go func() { defer fired.Done(); b.step() }()
				} else {
					if _, err := b.haSetPoweroffTimer(30, time.Now()); err != nil {
						t.Fatal(err)
					}
					b.clock.pass(30*time.Minute + time.Second)
					go func() { defer fired.Done(); b.stepHA(t) }()
				}
				waitUntil(t, "the sound", func() bool { return sounds() == 1 })
				if left := b.parentalStatusAt(time.Now()).PoweroffTimerRemaining; left != 1 {
					t.Fatalf("the display shows %d s: nobody would find the cancel button", left)
				}
				tc.cancel(t, b)
				if left := b.parentalStatusAt(time.Now()).PoweroffTimerRemaining; left != 0 {
					t.Fatalf("still shown after the cancel: %d s", left)
				}
				finish()
				fired.Wait()
				// Cancelling does not lift the lock of an expired sleep timer.
				b.expect(t, 0, source == "sleep timer")
				if b.shutdownSoundPlayed.Load() {
					t.Fatal("the next real shutdown would be silent")
				}
				b.nothingLeft(t)
			})
		}
	}
}

func TestDisplayCancelsHomeAssistantPoweroffWhileLocked(t *testing.T) {
	b := newSleepBox(t, nil)
	if _, err := b.haSetPoweroffTimer(30, time.Now()); err != nil {
		t.Fatal(err)
	}
	b.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	if w := b.display(`{"minutes":30}`); w.Code != 409 {
		t.Fatalf("a locked display started a timer: %d", w.Code)
	}
	if w := b.display(`{"minutes":0}`); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	b.expect(t, 0, true) // the lock stays
	b.nothingLeft(t)
	if w := b.display(`{"minutes":0}`); w.Code != 409 {
		t.Fatalf("nothing left to cancel, but %d", w.Code)
	}
}

// Once the agent has accepted the power-off, no cancel claims to have worked.
func TestCancelAfterHandOverIsReportedAsTooLate(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 30, "poweroff")
	b.clock.pass(30 * time.Minute)
	b.step()
	if w := b.display(`{"minutes":0}`); w.Code != 409 || !strings.Contains(w.Body.String(), "power_off_in_progress") {
		t.Fatalf("display: %d %s", w.Code, w.Body)
	}
	if err := b.changeParentalSleepTimer("cancel_sleep_timer", 0, nil, "", time.Now(), false); err != errTimerPoweroffTooLate {
		t.Fatalf("admin: %v", err)
	}
	for _, minutes := range []int{0, 30} {
		if _, err := b.haSetPoweroffTimer(minutes, time.Now()); err != errTimerPoweroffTooLate {
			t.Fatalf("home assistant, %d minutes: %v", minutes, err)
		}
	}
	// The power-off never happened: timers must not stay blocked.
	b.timerPowerAcceptedAt = time.Now().Add(-timerPoweroffGrace)
	if err := b.changeParentalSleepTimer("cancel_sleep_timer", 0, nil, "", time.Now(), false); err != nil {
		t.Fatal(err)
	}
	b.expect(t, 1, true)
	b.nothingLeft(t)
}

func TestRefusedPoweroffIsNotRepeated(t *testing.T) {
	b := newSleepBox(t, nil)
	b.agent.refuse.Store(true)
	b.start(t, 30, "poweroff")
	b.clock.pass(30 * time.Minute)
	b.step()
	b.expect(t, 1, true)
	if b.shutdownSoundPlayed.Load() {
		t.Fatal("the next real shutdown would be silent")
	}
	b.agent.refuse.Store(false)
	b.nothingLeft(t)
}

func TestLiftingTheLockKeepsTheBoxOn(t *testing.T) {
	b := newSleepBox(t, nil)
	sounds, finish := blockingShutdownSound(t, b)
	b.start(t, 30, "poweroff")
	b.clock.pass(30 * time.Minute)
	done := make(chan struct{})
	go func() { defer close(done); b.step() }()
	waitUntil(t, "the sound", func() bool { return sounds() == 1 })
	r := httptest.NewRequest(http.MethodPost, "/api/parental-control/action", strings.NewReader(`{"action":"resume_now"}`))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(b.login(t))
	w := httptest.NewRecorder()
	b.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	finish()
	<-done
	b.expect(t, 0, false)
	b.nothingLeft(t)
}

// login sets an admin password and returns a session.
func (b *sleepBox) login(t *testing.T) *http.Cookie {
	t.Helper()
	h := b.Handler()
	for _, step := range [][3]string{
		{http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`},
		{http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`},
	} {
		r := httptest.NewRequest(step[0], step[1], strings.NewReader(step[2]))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		for _, cookie := range w.Result().Cookies() {
			if step[1] == "/api/admin/login" && cookie.Name == adminSessionCookie {
				return cookie
			}
		}
	}
	t.Fatal("no admin session")
	return nil
}

// A backend restart keeps the action for a few minutes, a restart of the box
// ends it. Stopping and locking survive both.
func TestSleepTimerAcrossRestarts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		boot      string
		passed    time.Duration
		poweroffs int32
	}{
		{"backend restart, 4 minutes late", "boot-a", 34 * time.Minute, 1},
		{"backend restart, 10 minutes late", "boot-a", 40 * time.Minute, 0},
		{"box restart", "boot-b", 31 * time.Minute, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSleepBox(t, nil)
			b.start(t, 30, "poweroff")
			if tc.boot != "boot-a" {
				// The wall clock went on while the box was off.
				b.shiftDeadline(-tc.passed)
			}
			b.clock.pass(tc.passed)
			restarted := &sleepBox{agent: b.agent, clock: b.clock, API: &API{Store: b.Store, Connectivity: b.Connectivity, haBootID: bootedAs(tc.boot), haBootClock: b.clock.read}}
			restarted.step()
			restarted.expect(t, tc.poweroffs, true)
			restarted.nothingLeft(t)
		})
	}
}

// shiftDeadline moves the stored wall-clock times, which is what setting the
// wall clock by -d does to the time they seem to have left.
func (b *sleepBox) shiftDeadline(d time.Duration) {
	b.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		for _, at := range []*string{&r.SleepTimerEndsAt, &r.SleepReleaseAt} {
			if when, err := time.Parse(time.RFC3339, *at); err == nil {
				*at = when.Add(d).Format(time.RFC3339)
			}
		}
		r.SleepTimerBoundTo = r.SleepTimerEndsAt
	})
}

func TestSettingTheClockDoesNotMoveTheSleepTimer(t *testing.T) {
	for _, jump := range []time.Duration{14 * time.Hour, 29 * time.Minute, -2 * time.Hour} {
		for _, action := range []string{"stop", "poweroff"} {
			t.Run(jump.String()+" "+action, func(t *testing.T) {
				b := newSleepBox(t, nil)
				release := store.SleepReleaseSettings{Mode: "duration", Hours: 8}
				if err := b.changeParentalSleepTimer("sleep_timer", 30, &release, action, time.Now(), false); err != nil {
					t.Fatal(err)
				}
				b.shiftDeadline(-jump)
				if b.step() != "" {
					t.Fatal("ran at once after the clock was set")
				}
				status := b.parentalStatusAt(time.Now())
				if status.Locked || status.SleepTimerRemaining < 1785 || status.SleepTimerRemaining > 1802 {
					t.Fatalf("remaining %d s, locked %v", status.SleepTimerRemaining, status.Locked)
				}
				r := b.parentalRuntimeSnapshot()
				ends, _ := time.Parse(time.RFC3339, r.SleepTimerEndsAt)
				until, _ := time.Parse(time.RFC3339, r.SleepReleaseAt)
				if until.Sub(ends) != 8*time.Hour {
					t.Fatalf("release %v after the end", until.Sub(ends))
				}
				b.clock.pass(30 * time.Minute)
				b.step()
				want := int32(0)
				if action == "poweroff" {
					want = 1
				}
				b.expect(t, want, true)
			})
		}
	}
}

func TestSleepTimerWithoutBootClockOnlyStops(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 45, "stop")
	before := b.parentalRuntimeSnapshot()
	b.haBootClock = unreadableBootClock
	for _, action := range []string{"standby", "poweroff"} {
		if err := b.changeParentalSleepTimer("sleep_timer", 30, nil, action, time.Now(), false); err == nil {
			t.Fatalf("%s accepted without a boot clock", action)
		}
	}
	if after := b.parentalRuntimeSnapshot(); !reflect.DeepEqual(after, before) {
		t.Fatalf("a refused timer changed the running one: %+v", after)
	}
	b.start(t, 30, "stop")
}

// Standby is offered only if something that is set up can end it, and each of
// these ways really does.
func TestStandbyNeedsAWayToWake(t *testing.T) {
	knob := func(s *store.BoxSettings) {
		s.Rotary = store.RotarySettings{Enabled: true, ClockPin: 5, DataPin: 6, PressPin: 13, PressAction: "standby", PressPullMode: "up", PressDebounceMS: 30}
	}
	for _, tc := range []struct {
		name    string
		mutate  func(*store.BoxSettings)
		devices string
		running bool // the knob's GPIO line is open
		want    []string
		wake    func(*sleepBox)
	}{
		{name: "power button", want: []string{"power_button"}, devices: box85InputDevices, wake: func(b *sleepBox) { b.handlePowerButton(true); b.handlePowerButton(false) }},
		{name: "power button without standby mode", devices: box85InputDevices, mutate: func(s *store.BoxSettings) { s.Power.StandbyEnabled = false }},
		{name: "no power button"},
		{name: "knob", mutate: knob, running: true, want: []string{"rotary_button"}, wake: func(b *sleepBox) { b.onRotaryPress("standby") }},
		{name: "knob whose GPIO line did not open", mutate: knob},
		{name: "knob with another action", running: true, mutate: func(s *store.BoxSettings) { knob(s); s.Rotary.PressAction = "play_pause" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSleepBox(t, tc.mutate)
			if err := os.WriteFile(inputDevicesFile, []byte(tc.devices), 0o644); err != nil {
				t.Fatal(err)
			}
			if tc.running {
				manager, err := gpio.NewButtonManager(&gpio.SimulatedBackend{}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { manager.Close() })
				b.rotaryPressManager = manager
			}
			if got := b.standbyWakeSources(b.standbySettings()); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("wake sources %v, want %v", got, tc.want)
			}
			w := b.display(`{"minutes":30,"action":"standby"}`)
			if tc.want == nil {
				if w.Code != 400 || !strings.Contains(w.Body.String(), "action_unavailable") {
					t.Fatalf("standby without a way to wake: %d %s", w.Code, w.Body)
				}
				return
			}
			if w.Code != 200 {
				t.Fatalf("start: %d %s", w.Code, w.Body)
			}
			b.clock.pass(30 * time.Minute)
			b.step()
			if !b.StandbyActive() {
				t.Fatal("no standby")
			}
			tc.wake(b)
			if b.StandbyActive() {
				t.Fatal("the box did not wake")
			}
		})
	}
}

func TestStandbyIsSkippedIfTheWakeButtonIsGone(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 30, "standby")
	if err := os.WriteFile(inputDevicesFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b.clock.pass(30 * time.Minute)
	b.step()
	if b.StandbyActive() {
		t.Fatal("nothing could wake this box")
	}
	b.expect(t, 0, true)
}

// Parent apps and chat bots can only stop playback with the timer.
func TestOnlyDisplayAndAdminMaySwitchOff(t *testing.T) {
	b := newSleepBox(t, nil)
	if _, err := b.Store.CreateScopedAppPairing("Parent", "parent-token", "parent"); err != nil {
		t.Fatal(err)
	}
	session := b.login(t)
	post := func(authorize func(*http.Request), body string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/parental-control/action", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		authorize(r)
		w := httptest.NewRecorder()
		b.Handler().ServeHTTP(w, r)
		return w.Code
	}
	app := func(r *http.Request) { r.Header.Set("Authorization", "Bearer parent-token") }
	admin := func(r *http.Request) { r.AddCookie(session) }
	for _, action := range []string{"standby", "poweroff"} {
		body := `{"action":"sleep_timer","minutes":30,"sleep_action":"` + action + `"}`
		if code := post(app, body); code != http.StatusForbidden {
			t.Errorf("parent app, %s: %d", action, code)
		}
		if got := b.parentalRuntimeSnapshot(); got.SleepTimerEndsAt != "" {
			t.Fatal("a refused request started a timer")
		}
		if code := post(admin, body); code != 200 {
			t.Errorf("admin, %s: %d", action, code)
		}
		if got := b.parentalRuntimeSnapshot().SleepTimerAction; got != action {
			t.Errorf("stored action %q, want %q", got, action)
		}
		if code := post(app, `{"action":"sleep_timer","minutes":30}`); code != 200 {
			t.Errorf("parent app without an action: %d", code)
		}
		if got := b.parentalRuntimeSnapshot().SleepTimerAction; got != "" {
			t.Errorf("an app timer kept the action %q", got)
		}
		if code := post(app, `{"action":"cancel_sleep_timer"}`); code != 200 {
			t.Errorf("cancel: %d", code)
		}
	}
	if code := post(admin, `{"action":"sleep_timer","minutes":30,"sleep_action":"explode"}`); code != 400 {
		t.Errorf("unknown action: %d", code)
	}
}

func TestDisplayTimerActionNeedsThePIN(t *testing.T) {
	b := newSleepBox(t, nil)
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	// With a timer running, replacing it needs the PIN.
	b.start(t, 5, sleepActionStop)
	ends := b.parentalRuntimeSnapshot().SleepTimerEndsAt
	if w := b.display(`{"minutes":30,"pin":"0000","action":"poweroff"}`); w.Code != 403 || b.parentalRuntimeSnapshot().SleepTimerEndsAt != ends {
		t.Fatalf("wrong PIN: %d", w.Code)
	}
	if w := b.display(`{"minutes":30,"pin":"1234","action":"poweroff"}`); w.Code != 200 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if w := b.display(`{"minutes":0,"pin":"0000"}`); w.Code != 403 || b.parentalRuntimeSnapshot().SleepTimerAction != "poweroff" {
		t.Fatalf("cancel with a wrong PIN: %d", w.Code)
	}
	if w := b.display(`{"minutes":30,"pin":"1234","action":"reboot"}`); w.Code != 400 || b.parentalRuntimeSnapshot().SleepTimerAction != "poweroff" {
		t.Fatalf("unknown action: %d", w.Code)
	}
}

func TestDisplayOffersActionsAndRemembersTheLast(t *testing.T) {
	b := newSleepBox(t, nil)
	offer := func(addr string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/api/parental-control/touch-sleep", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		b.Handler().ServeHTTP(w, r)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	expect := func(action string, actions ...any) {
		t.Helper()
		if code, body := offer("127.0.0.1:1"); code != 200 || body["action"] != action || !reflect.DeepEqual(body["actions"], actions) {
			t.Fatalf("offer %d %v, want %s of %v", code, body, action, actions)
		}
	}
	if code, _ := offer("192.0.2.10:1"); code != 403 {
		t.Fatalf("another device read the offer: %d", code)
	}
	expect("stop", "stop", "standby", "poweroff")
	save := func(c store.TouchSleepConfig) {
		t.Helper()
		if err := b.Store.SaveTouchSleepConfig(c); err != nil {
			t.Fatal(err)
		}
	}
	save(store.TouchSleepConfig{Enabled: true, DefaultAction: "poweroff"})
	expect("poweroff", "stop", "standby", "poweroff")
	b.display(`{"minutes":30,"action":"standby"}`)
	expect("poweroff", "stop", "standby", "poweroff") // remembering is off
	save(store.TouchSleepConfig{Enabled: true, DefaultAction: "poweroff", RememberAction: true})
	b.display(`{"minutes":30,"action":"standby"}`)
	expect("standby", "stop", "standby", "poweroff")
	if err := os.WriteFile(inputDevicesFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	expect("poweroff", "stop", "poweroff") // the remembered action is gone
	b.Connectivity = nil
	expect("stop", "stop")
	save(store.TouchSleepConfig{})
	if code, _ := offer("127.0.0.1:1"); code != 403 {
		t.Fatalf("a disabled timer is offered: %d", code)
	}
}

func TestAdminSleepTimerSettings(t *testing.T) {
	b := newSleepBox(t, nil)
	session := b.login(t)
	call := func(method, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, "/api/admin/parental/touch-sleep", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(session)
		w := httptest.NewRecorder()
		b.Handler().ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, got := call("GET", ""); code != 200 || got["default_action"] != "stop" || got["fade_out"] != true || got["remember_action"] != false {
		t.Fatalf("defaults: %d %v", code, got)
	}
	if code, got := call("POST", `{"enabled":true,"pin":"1234","default_action":"poweroff","remember_action":true,"fade_out":false}`); code != 200 || got["default_action"] != "poweroff" || got["fade_out"] != false || got["remember_action"] != true {
		t.Fatalf("save: %d %v", code, got)
	}
	if b.sleepTimerFade() != 0 {
		t.Fatal("the fade is still on")
	}
	// A browser with the previous page open sends only these fields.
	if code, got := call("POST", `{"enabled":false}`); code != 200 || got["default_action"] != "poweroff" || got["fade_out"] != false || got["pin_required"] != true || got["enabled"] != false {
		t.Fatalf("old page: %d %v", code, got)
	}
	if code, _ := call("POST", `{"enabled":true,"default_action":"reboot"}`); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}
}

// The real monitor, without simulated steps: lock first, then one power-off.
func TestMonitorRunsTheSleepTimerAction(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 30, "poweroff")
	b.clock.pass(30*time.Minute - time.Second)
	b.StartParentalControlMonitor(t.Context())
	waitUntil(t, "the power-off", func() bool { return b.agent.count.Load() == 1 })
	b.expect(t, 1, true)
	time.Sleep(2500 * time.Millisecond) // one more monitor step
	b.expect(t, 1, true)
}

func TestDisplayTimerIsFreeOnlyWhileNoneRuns(t *testing.T) {
	b := newSleepBox(t, nil)
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	required := func() bool { return b.parentalStatusAt(time.Now()).TouchSleepPINRequired }
	if required() {
		t.Fatal("PIN asked although no timer runs")
	}
	if w := b.display(`{"minutes":10}`); w.Code != 200 {
		t.Fatalf("first timer: %d %s", w.Code, w.Body)
	}
	ends := b.parentalRuntimeSnapshot().SleepTimerEndsAt
	if !required() {
		t.Fatal("no PIN asked for a running timer")
	}
	for _, body := range []string{`{"minutes":600}`, `{"minutes":0}`, `{"minutes":600,"pin":"0000"}`} {
		if w := b.display(body); w.Code != 403 {
			t.Fatalf("%s: %d", body, w.Code)
		}
	}
	if got := b.parentalRuntimeSnapshot().SleepTimerEndsAt; got != ends {
		t.Fatalf("timer changed: %s", got)
	}
	if w := b.display(`{"minutes":30,"pin":"1234"}`); w.Code != 200 {
		t.Fatalf("with PIN: %d %s", w.Code, w.Body)
	}
}
