package server

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/displayprofile"
	"mupibox/internal/store"
)

type touchDriverAgent struct {
	mu       sync.Mutex
	requests []bool
	fail     bool
}

func (g *touchDriverAgent) calls() []bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]bool(nil), g.requests...)
}

func touchDriverTestAPI(t *testing.T, profile string) (*API, *touchDriverAgent) {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "config.txt")
	lines := []string{"[all]"}
	if p, ok := displayprofile.Get(profile); ok {
		lines = append(lines, displayprofile.BeginMarker, displayprofile.ProfileTag+p.ID, displayprofile.DSI0Tag+"false")
		lines = append(lines, displayprofile.ConfigLines(p, false)...)
		lines = append(lines, displayprofile.EndMarker)
	}
	if err := os.WriteFile(config, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := displayBootConfigPaths
	displayBootConfigPaths = []string{config}
	t.Cleanup(func() { displayBootConfigPaths = old })
	socket := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	agent := &touchDriverAgent{}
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
				if req["action"] != "waveshare43-touch" {
					_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true})
					return
				}
				enabled, _ := req["enabled"].(bool)
				agent.mu.Lock()
				agent.requests = append(agent.requests, enabled)
				fail := agent.fail && enabled
				agent.mu.Unlock()
				if fail {
					_ = json.NewEncoder(conn).Encode(map[string]any{"ok": false, "error": "expected one FT5x06 touch controller at 0x38, found 0"})
					return
				}
				status := "off"
				if enabled {
					status = "running on 10-0038"
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "changed": true, "data": `{"status":"` + status + `"}`})
			}()
		}
	}()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db, Player: testPlayer(t), Connectivity: &connectivity.Manager{AgentSocket: socket}}, agent
}

func savedTouchDriver(t *testing.T, api *API) bool {
	t.Helper()
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	return settings.Display.Waveshare43TouchDriver
}

func TestTouchDriverEnableAndDisable(t *testing.T) {
	api, agent := touchDriverTestAPI(t, waveshare43TouchProfile)
	handler := api.Handler()
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/display", "")
	var status displayAdminStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.TouchDriverAvailable || status.TouchDriverEnabled {
		t.Fatalf("display status: %+v %v", status, err)
	}
	w = ttsRequest(t, handler, http.MethodPut, "/api/admin/display/touch-driver", `{"enabled":true}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "running on 10-0038") {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	if !savedTouchDriver(t, api) {
		t.Fatal("enabled driver not saved")
	}
	w = ttsRequest(t, handler, http.MethodPut, "/api/admin/display/touch-driver", `{"enabled":false}`)
	if w.Code != http.StatusOK || savedTouchDriver(t, api) {
		t.Fatalf("disable: %d %s saved=%v", w.Code, w.Body.String(), savedTouchDriver(t, api))
	}
	if got := agent.calls(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("agent requests %v", got)
	}
}

func TestTouchDriverRefusedForOtherDisplayProfiles(t *testing.T) {
	api, agent := touchDriverTestAPI(t, "waveshare-7-a")
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/display/touch-driver", `{"enabled":true}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if len(agent.calls()) != 0 || savedTouchDriver(t, api) {
		t.Fatal("the driver must not start for another display profile")
	}
}

func TestTouchDriverFailedStartIsUndoneAndNotSaved(t *testing.T) {
	api, agent := touchDriverTestAPI(t, waveshare43TouchProfile)
	agent.fail = true
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/display/touch-driver", `{"enabled":true}`)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "touch controller") {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if savedTouchDriver(t, api) {
		t.Fatal("a failed start was saved")
	}
	if got := agent.calls(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("a failed start must be undone in the agent: %v", got)
	}
}

func TestGeneralSettingsSaveKeepsTheTouchDriver(t *testing.T) {
	api, _ := touchDriverTestAPI(t, waveshare43TouchProfile)
	handler := api.Handler()
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/display/touch-driver", `{"enabled":true}`); w.Code != http.StatusOK {
		t.Fatalf("enable: %d", w.Code)
	}
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	// The admin page rebuilds the display object from its form fields.
	display, _ := payload["display"].(map[string]any)
	delete(display, "waveshare43_touch_driver")
	body, _ := json.Marshal(payload)
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(body)); w.Code != http.StatusOK {
		t.Fatalf("settings save: %d %s", w.Code, w.Body.String())
	}
	if !savedTouchDriver(t, api) {
		t.Fatal("a general settings save switched the touch driver off")
	}
	display["waveshare43_touch_driver"] = false
	body, _ = json.Marshal(payload)
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(body)); w.Code != http.StatusOK || !savedTouchDriver(t, api) {
		t.Fatal("the general settings payload must not change the touch driver")
	}
}

func TestTouchDriverSyncAtStartSendsTheSavedChoice(t *testing.T) {
	api, agent := touchDriverTestAPI(t, waveshare43TouchProfile)
	api.syncWaveshare43Touch()
	settings, _, _ := api.Store.LoadBoxSettings()
	settings.Display.Waveshare43TouchDriver = true
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api.syncWaveshare43Touch()
	deadline := time.Now().Add(time.Second)
	for len(agent.calls()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := agent.calls(); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("sync requests %v", got)
	}
}
