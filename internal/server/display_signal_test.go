package server

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

func displaySignalTestAPI(t *testing.T, keep bool) (*API, chan map[string]any) {
	t.Helper()
	conn, requests := fakeSystemAgent(t, map[string]any{"ok": true, "data": "{}"})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80, KeepSignalWhenOff: keep}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	a.displaySignal.settle = 20 * time.Millisecond
	return a, requests
}

func uiBacklight(t *testing.T, a *API, power string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/ui/display/backlight", strings.NewReader(`{"power":"`+power+`","brightness":80}`))
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", power, w.Code, w.Body.String())
	}
}

// agentActions collects the agent requests that arrive within d.
func agentActions(requests chan map[string]any, d time.Duration) []string {
	var out []string
	deadline := time.After(d)
	for {
		select {
		case req := <-requests:
			action, _ := req["action"].(string)
			if action == "display-signal" {
				if on, _ := req["enabled"].(bool); on {
					action += " on"
				} else {
					action += " off"
				}
			}
			out = append(out, action)
		case <-deadline:
			return out
		}
	}
}

// "Display off" from the UI also stops the display signal; activity (a
// card, a button, a touch) brings signal and backlight back.
func TestDisplayOffStopsTheSignalAndActivityWakesIt(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	uiBacklight(t, a, "off")
	if got := strings.Join(agentActions(requests, 300*time.Millisecond), ","); got != "display-backlight,display-signal off" {
		t.Fatalf("off: %s", got)
	}
	a.noteUIActivity()
	if got := strings.Join(agentActions(requests, 300*time.Millisecond), ","); got != "display-signal on,display-backlight" {
		t.Fatalf("wake: %s", got)
	}
	if a.displaySignalOff() {
		t.Fatal("signal must be on again")
	}
}

// "Keep the signal" leaves "display off" as before; switching on again
// before the switch-off happened leaves the UI running.
func TestDisplaySignalStaysWhenKeptOrSwitchedOnAgain(t *testing.T) {
	a, requests := displaySignalTestAPI(t, true)
	uiBacklight(t, a, "off")
	if got := strings.Join(agentActions(requests, 200*time.Millisecond), ","); got != "display-backlight" {
		t.Fatalf("kept: %s", got)
	}
	// The settle waits for the test instead of the clock, so "on" arrives
	// within it on every run (it used to be a 20 ms race against the test).
	b, requests2 := displaySignalTestAPI(t, false)
	settle := gateDisplaySignalSettle(b)
	uiBacklight(t, b, "off")
	// The reservation is taken before the answer, so the "on" below always
	// finds it, however late the background work starts.
	if !b.displaySignalOff() {
		t.Fatal("the switch-off must hold its reservation when the request is answered")
	}
	uiBacklight(t, b, "on")
	settle <- struct{}{}
	b.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests2), ","); got != "display-backlight,display-backlight" {
		t.Fatalf("on again: %s", got)
	}
	if b.displaySignalOff() {
		t.Fatal("a cancelled switch-off must clear its off reservation")
	}
	// Regression: after one quick wake another Display-Off must still
	// switch the hardware signal off rather than silently no-op.
	uiBacklight(t, b, "off")
	settle <- struct{}{}
	b.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests2), ","); got != "display-backlight,display-signal off" {
		t.Fatalf("second off: %s", got)
	}
}

// An "on" from the UI that reaches the backend only after the switch-off has
// finished (the agent stopped the UI) must wake the display again; before,
// it only bumped the generation and the display stayed dark.
func TestDisplayOnAfterAFinishedSwitchOffWakesTheDisplay(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	settle := gateDisplaySignalSettle(a)
	uiBacklight(t, a, "off")
	settle <- struct{}{}
	a.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests), ","); got != "display-backlight,display-signal off" {
		t.Fatalf("off: %s", got)
	}
	if !a.displaySignalOff() {
		t.Fatal("the switch-off did not finish")
	}
	uiBacklight(t, a, "on")
	a.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests), ","); got != "display-backlight,display-signal on,display-backlight" {
		t.Fatalf("on after the switch-off: %s", got)
	}
	if a.displaySignalOff() {
		t.Fatal("the display must be on again")
	}
	// A second "on" does nothing more.
	uiBacklight(t, a, "on")
	a.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests), ","); got != "display-backlight" {
		t.Fatalf("second on: %s", got)
	}
}

// Off -> On -> Off within the settle: the second Off takes the place of the
// cancelled one instead of being ignored because of its reservation.
func TestQuickOffOnOffStillSwitchesTheSignalOff(t *testing.T) {
	a, requests := displaySignalTestAPI(t, false)
	settle := gateDisplaySignalSettle(a)
	uiBacklight(t, a, "off")
	uiBacklight(t, a, "on")
	uiBacklight(t, a, "off")
	for i := 1; i <= 2; i++ {
		select {
		case settle <- struct{}{}:
		case <-time.After(5 * time.Second):
			t.Fatalf("switch-off %d never started", i)
		}
	}
	a.backgroundWG.Wait()
	if got := strings.Join(drainAgentActions(requests), ","); got != "display-backlight,display-backlight,display-backlight,display-signal off" {
		t.Fatalf("off, on, off: %s", got)
	}
	if !a.displaySignalOff() {
		t.Fatal("the display must be off after the last Off")
	}
}

// An Off while a wake is still with the agent must not take over the
// reservation: the wake's success would clear it, and the signal would go
// off with no touch watch left to wake it. Afterwards Off works normally.
func TestAnOffDuringAWakeDoesNotTakeOver(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	release := make(chan struct{})
	actions := make(chan string, 32)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var req map[string]any
				_ = json.NewDecoder(conn).Decode(&req)
				action, _ := req["action"].(string)
				if action == "display-signal" {
					if on, _ := req["enabled"].(bool); on {
						action += " on"
					} else {
						action += " off"
					}
				}
				actions <- action
				if action == "display-signal on" {
					<-release // the agent is still starting the UI
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "data": "{}"})
			}()
		}
	}()
	a, _ := displaySignalTestAPI(t, false)
	a.Connectivity = &connectivity.Manager{AgentSocket: socket}
	settle := gateDisplaySignalSettle(a)
	uiBacklight(t, a, "off")
	woke := make(chan struct{})
	go func() { a.wakeDisplaySignal("touch"); close(woke) }()
	for got := ""; got != "display-signal on"; {
		select {
		case got = <-actions:
		case <-time.After(5 * time.Second):
			t.Fatal("the wake never reached the agent")
		}
	}
	a.displaySignal.mu.Lock()
	before := a.displaySignal.offGen
	a.displaySignal.mu.Unlock()
	uiBacklight(t, a, "off")
	a.displaySignal.mu.Lock()
	after := a.displaySignal.offGen
	a.displaySignal.mu.Unlock()
	if after != before {
		t.Fatal("an Off during a running wake took over the reservation")
	}
	close(release)
	<-woke
	settle <- struct{}{} // the first switch-off gives up
	a.backgroundWG.Wait()
	if a.displaySignalOff() {
		t.Fatal("the wake must have switched the display on")
	}
	for len(actions) > 0 {
		if got := <-actions; got == "display-signal off" {
			t.Fatal("the signal must not go off during or after the wake")
		}
	}
	uiBacklight(t, a, "off")
	settle <- struct{}{}
	a.backgroundWG.Wait()
	if !a.displaySignalOff() {
		t.Fatal("a later Off must work again")
	}
}

// gateDisplaySignalSettle makes every switch-off wait for one send on the
// returned channel instead of the settle time.
func gateDisplaySignalSettle(a *API) chan<- struct{} {
	gate := make(chan struct{})
	a.displaySignal.sleep = func(time.Duration) { <-gate }
	return gate
}

// drainAgentActions returns the agent requests that have already arrived.
// After backgroundWG.Wait() that is all of them: the fake agent records a
// request before it answers.
func drainAgentActions(requests chan map[string]any) []string {
	var out []string
	for {
		select {
		case req := <-requests:
			action, _ := req["action"].(string)
			if action == "display-signal" {
				if on, _ := req["enabled"].(bool); on {
					action += " on"
				} else {
					action += " off"
				}
			}
			out = append(out, action)
		default:
			return out
		}
	}
}

// A wake while the agent is still stopping the UI must not leave the UI
// stopped: the switch-off notices it and switches the signal on again.
func TestWakeDuringSwitchOffBringsTheUIBack(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	release := make(chan struct{})
	actions := make(chan string, 16)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var req map[string]any
				_ = json.NewDecoder(conn).Decode(&req)
				action, _ := req["action"].(string)
				if action == "display-signal" {
					if on, _ := req["enabled"].(bool); on {
						action += " on"
					} else {
						action += " off"
						<-release // the agent is still stopping the UI
					}
				}
				actions <- action
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "data": "{}"})
			}()
		}
	}()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: &connectivity.Manager{AgentSocket: socket}, Store: db}
	a.displaySignal.settle = time.Millisecond
	done := make(chan struct{})
	go func() { a.switchDisplaySignalOff(false); close(done) }()
	time.Sleep(100 * time.Millisecond) // the off request is with the agent
	a.noteUIActivity()                 // wake: the agent has not stopped the UI yet
	time.Sleep(100 * time.Millisecond)
	close(release)
	<-done
	var got []string
	for len(actions) > 0 {
		got = append(got, <-actions)
	}
	time.Sleep(100 * time.Millisecond)
	for len(actions) > 0 {
		got = append(got, <-actions)
	}
	if n := len(got); n == 0 || got[n-1] != "display-signal on" {
		t.Fatalf("the UI must come back after the stop: %v", got)
	}
	if a.displaySignalOff() {
		t.Fatal("successful early wake must clear off state for the next cycle")
	}
}

// If the agent fails to start Qt once, the backend must keep its display-off
// state rather than forgetting that the UI is still stopped. A second wake
// event can then retry without requiring a full Raspberry Pi reboot.
func TestWakeDisplaySignalCanRetryAfterAgentFailure(t *testing.T) {
	a, _ := displaySignalTestAPI(t, false)
	healthy := a.Connectivity
	failing, _ := fakeSystemAgent(t, map[string]any{"ok": false, "error": "temporary restart failure"})
	a.Connectivity = failing
	a.displaySignal.off = true

	a.wakeDisplaySignal("first touch")
	if !a.displaySignalOff() {
		t.Fatal("failed UI restart must retain off state for retry")
	}

	a.Connectivity = healthy
	a.wakeDisplaySignal("second touch")
	if a.displaySignalOff() {
		t.Fatal("successful retry must clear display-off state")
	}
}

// slowStopAgent answers "signal off" only after release, like the real agent
// while it stops the UI, and handles one request after the other.
func slowStopAgent(t *testing.T, release <-chan struct{}) (*connectivity.Manager, <-chan string) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	actions := make(chan string, 32)
	var one sync.Mutex
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var req map[string]any
				_ = json.NewDecoder(conn).Decode(&req)
				action, _ := req["action"].(string)
				if action == "display-signal" {
					one.Lock()
					defer one.Unlock()
					if on, _ := req["enabled"].(bool); on {
						action += " on"
					} else {
						action += " off"
						actions <- "stopping"
						<-release
					}
				}
				actions <- action
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "data": "{}"})
			}()
		}
	}()
	return &connectivity.Manager{AgentSocket: socket}, actions
}

func TestTouchWhileTheUIStopsWakesTheDisplay(t *testing.T) {
	event := func(typ, code uint16, value int32) []byte {
		buf := make([]byte, inputEventSize())
		binary.NativeEndian.PutUint16(buf[len(buf)-8:], typ)
		binary.NativeEndian.PutUint16(buf[len(buf)-6:], code)
		binary.NativeEndian.PutUint32(buf[len(buf)-4:], uint32(value))
		return buf
	}
	for name, tc := range map[string]struct {
		events [][]byte
		wakes  bool
	}{
		"multitouch panel":          {[][]byte{event(evAbs, absMTTrackingID, 7), event(evAbs, 0x35, 120), event(0, 0, 0)}, true},
		"single touch panel":        {[][]byte{event(evAbs, 0, 120), event(evKey, btnTouch, 1), event(0, 0, 0)}, true},
		"finger is still lifted":    {[][]byte{event(evAbs, absMTTrackingID, -1), event(evKey, btnTouch, 0), event(0, 0, 0)}, false},
		"finger moves on the glass": {[][]byte{event(evAbs, 0x35, 120), event(evAbs, 0x36, 80), event(0, 0, 0)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			oldFile, oldDir := inputDevicesFile, devInputDir
			inputDevicesFile, devInputDir = filepath.Join(dir, "devices"), dir
			t.Cleanup(func() { inputDevicesFile, devInputDir = oldFile, oldDir })
			if err := os.WriteFile(inputDevicesFile, []byte("N: Name=\"touch\"\nH: Handlers=mouse0 event3\nB: KEY=400 0 0 0 0 0\nB: ABS=260800000000003\n\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if devices := listInputDevices(); len(devices) != 1 || !devices[0].isTouchscreen() {
				t.Fatalf("no touchscreen in the test: %+v", devices)
			}
			fifo := filepath.Join(dir, "event3")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			release := make(chan struct{})
			agent, actions := slowStopAgent(t, release)
			a := &API{Connectivity: agent, Store: db}
			a.displaySignal.settle = time.Millisecond
			a.backgroundContext()
			t.Cleanup(a.backgroundCancel)
			done := make(chan struct{})
			go func() { a.switchDisplaySignalOff(false); close(done) }()
			for action := range actions {
				if action == "stopping" {
					break
				}
			}
			// Like the kernel, a pipe opened this way has no place for events
			// that nobody is listening to.
			var panel *os.File
			for deadline := time.Now().Add(300 * time.Millisecond); panel == nil; time.Sleep(5 * time.Millisecond) {
				if panel, err = os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err != nil && time.Now().After(deadline) {
					close(release)
					<-done
					t.Fatalf("nobody watches the touchscreen while the UI stops: %v", err)
				}
			}
			defer panel.Close()
			for _, raw := range tc.events { // tapped while the agent stops the UI
				if _, err := panel.Write(raw); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(100 * time.Millisecond)
			close(release)
			<-done
			for deadline := time.Now().Add(2 * time.Second); a.displaySignalOff() == tc.wakes && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
			if a.displaySignalOff() == tc.wakes {
				t.Fatalf("display off = %v after the touch", tc.wakes)
			}
			if tc.wakes {
				return
			}
			// Once the UI is stopped, any event wakes the display as before.
			if _, err := panel.Write(tc.events[0]); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(2 * time.Second); a.displaySignalOff(); time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the display does not wake after the stop")
				}
			}
		})
	}
}
