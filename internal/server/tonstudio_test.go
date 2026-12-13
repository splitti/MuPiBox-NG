package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestTonstudioDeviceDiscoveryExcludesMonitorsAndUsesStableNames(t *testing.T) {
	raw := `[
  {"type":"PipeWire:Interface:Node","id":13,"info":{"props":{"media.class":"Audio/Source","node.name":"bluez_input.01.headset","node.description":"AirPods Mic","device.api":"bluez5"}}},
  {"type":"PipeWire:Interface:Node","id":14,"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform","node.description":"MuPiHat"}}},
  {"type":"PipeWire:Interface:Node","id":15,"info":{"props":{"media.class":"Audio/Source","node.name":"alsa_output.platform.monitor"}}},
  {"type":"PipeWire:Interface:Device","id":16,"info":{"props":{"media.class":"Audio/Source","node.name":"not-a-node"}}}
 ]`
	got, err := parseStudioDevices([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Inputs) != 1 || got.Inputs[0].ID != "bluez_input.01.headset" || !got.Inputs[0].Bluetooth {
		t.Fatalf("input discovery: %#v", got.Inputs)
	}
	if len(got.Outputs) != 1 || got.Outputs[0].ID != "alsa_output.platform" {
		t.Fatalf("outputs: %#v", got.Outputs)
	}
	if studioHasDevice(got.Inputs, got.Outputs[0].ID) {
		t.Fatal("output accepted as microphone")
	}
}

func TestTonstudioRecordingNamesAreStrict(t *testing.T) {
	valid := []string{"aufnahme-20261025-012300.123456789.wav", "aufnahme-demo.wav"}
	invalid := []string{"../aufnahme-a.wav", "aufnahme-../secret.wav", "aufnahme-test.mp3", "aufnahme-ö.wav", "/tmp/aufnahme.wav", "aufnahme-TEST.wav", "foo.wav"}
	for _, s := range valid {
		if !validStudioRecording(s) {
			t.Errorf("valid rejected: %s", s)
		}
	}
	for _, s := range invalid {
		if validStudioRecording(s) {
			t.Errorf("unsafe accepted: %s", s)
		}
	}
}

func TestTonstudioTouchLauncherAndLocalAccess(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 70},
		Display:  store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{Tonstudio: store.TonstudioServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, MusicDir: t.TempDir(), Player: testPlayer(t)}
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "apps", Labels: map[string]string{"de": "Apps"},
		Rows: []store.Row{{ID: "tonstudio", Provider: "tonstudio", Labels: map[string]string{"de": "Tonstudio"}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	if len(home.Categories) == 0 || len(home.Categories[0].Rows) == 0 ||
		len(home.Categories[0].Rows[0].Items) != 1 ||
		home.Categories[0].Rows[0].Items[0].Kind != "tonstudio-app" {
		t.Fatalf("touch content launcher not rendered: %#v", home)
	}
	items := api.tonstudioItemsForRow(HomeRowConfig{ID: "app"})
	if len(items) != 1 || items[0].Kind != "tonstudio-app" || items[0].Requires != "" {
		t.Fatalf("invalid launcher: %#v", items)
	}
	mux := http.NewServeMux()
	api.registerTonstudioRoutes(mux)
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/tonstudio/stop", nil)
	request.RemoteAddr = "10.0.0.22:42000"
	mux.ServeHTTP(rec, request)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote mic control status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/tonstudio/recordings", nil)
	request.RemoteAddr = "127.0.0.1:50505"
	mux.ServeHTTP(rec, request)
	if rec.Code != http.StatusOK {
		t.Fatalf("touch recordings code=%d body=%s", rec.Code, rec.Body.String())
	}
	var entries []any
	if err = json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || len(entries) != 0 {
		t.Fatalf("recordings=%s err=%v", rec.Body.String(), err)
	}
	cfg.Services.Tonstudio.Enabled = false
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if len(api.tonstudioItemsForRow(HomeRowConfig{ID: "app"})) != 0 {
		t.Fatal("disabled launcher present")
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, request)
	if rec.Code != http.StatusConflict {
		t.Fatalf("disabled API status=%d", rec.Code)
	}
}

func TestTonstudioRejectsUnsafeActionsBeforeRunningAudio(t *testing.T) {
	a := &API{}
	if err := a.studioStart("delete-everything", "foo", "bar"); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("mode validation failed: %v", err)
	}
}

func TestTonstudioExperimentalLiveModeRequiresAdministratorOptIn(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{MaxVolume: 60, StartupVolume: 20},
		Display:  store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{Tonstudio: store.TonstudioServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, MusicDir: t.TempDir(), Player: testPlayer(t)}
	if api.studioLiveEnabled() {
		t.Fatal("live microphone enabled without parent opt-in")
	}
	err = api.studioStart("stage", "device", "speaker")
	if err == nil || !strings.Contains(err.Error(), "enabled") {
		t.Fatalf("stage bypassed admin gate: %v", err)
	}
	status := api.studioStatus()
	if status["live_enabled"] != false {
		t.Fatalf("unexpected status: %#v", status)
	}
}
