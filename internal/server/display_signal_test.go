package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	b, requests2 := displaySignalTestAPI(t, false)
	uiBacklight(t, b, "off")
	uiBacklight(t, b, "on")
	if got := strings.Join(agentActions(requests2, 300*time.Millisecond), ","); got != "display-backlight,display-backlight" {
		t.Fatalf("on again: %s", got)
	}
	if b.displaySignalOff() {
		t.Fatal("a cancelled switch-off must clear its off reservation")
	}
	// Regression: after one quick wake another Display-Off must still
	// switch the hardware signal off rather than silently no-op.
	uiBacklight(t, b, "off")
	if got := strings.Join(agentActions(requests2, 300*time.Millisecond), ","); got != "display-backlight,display-signal off" {
		t.Fatalf("second off: %s", got)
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
