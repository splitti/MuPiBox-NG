package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func sdkTestFixture(t *testing.T, perms []string) (*API, *pluginapps.Manager) {
	t.Helper()
	root := t.TempDir()
	manager := &pluginapps.Manager{Root: root}
	raw, err := json.Marshal(perms)
	if err != nil {
		t.Fatal(err)
	}
	pkg := examplePluginPayload(t, string(raw))
	if _, err := manager.Install(pkg, perms); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", Theme: "modern-dark", Audio: store.AudioSettings{MaxVolume: 65, StartupVolume: 40},
		Display: store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{
			Games:         store.GamesServiceSettings{Enabled: true},
			CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true},
		},
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db, Version: "0.2.0-test"}, manager
}

func sdkInvoke(t *testing.T, api *API, manager *pluginapps.Manager, method, payload string) *httptest.ResponseRecorder {
	t.Helper()
	if payload == "" {
		payload = "{}"
	}
	body, err := json.Marshal(map[string]any{"method": method, "payload": json.RawMessage(payload)})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/plugin-apps/bridge", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	api.handlePluginAppBridge(rec, req, manager, "community.tictactoe")
	return rec
}

func TestPluginSDKPermissionsDenyByDefault(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"storage"})
	for _, method := range []string{
		"device.info", "device.system", "device.display", "device.audio", "device.metrics", "library.folders", "library.tracks", "library.play",
		"playback.status", "playback.queue", "playback.transport", "playback.control", "playback.seek", "playback.volume", "playback.select",
	} {
		rec := sdkInvoke(t, api, manager, method, `{"action":"next"}`)
		if rec.Code != http.StatusForbidden {
			t.Errorf("method %s: expected 403, got %d: %s", method, rec.Code, rec.Body.String())
		}
	}
	capabilities := sdkInvoke(t, api, manager, "host.capabilities", "{}")
	if capabilities.Code != http.StatusOK {
		t.Fatalf("capability discovery: %d %s", capabilities.Code, capabilities.Body.String())
	}
	var discovery struct {
		SDKRevision            string `json:"sdkRevision"`
		LibraryTrackReferences bool   `json:"libraryTrackReferences"`
		Methods                []struct {
			Method  string `json:"method"`
			Granted bool   `json:"granted"`
		} `json:"methods"`
	}
	if err := json.Unmarshal(capabilities.Body.Bytes(), &discovery); err != nil {
		t.Fatal(err)
	}
	if discovery.SDKRevision != "1.2" || !discovery.LibraryTrackReferences || len(discovery.Methods) != len(pluginSDKCapabilities) {
		t.Fatalf("capability inventory mismatch: %#v", discovery)
	}
	for _, cap := range discovery.Methods {
		if strings.HasPrefix(cap.Method, "playback.") && cap.Granted {
			t.Fatalf("unauthorized playback method advertised as granted: %s", cap.Method)
		}
	}
	if rec := sdkInvoke(t, api, manager, "admin.shutdown", "{}"); rec.Code != http.StatusBadRequest {
		t.Fatalf("arbitrary host action accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPluginSDKRedactionAndBoundedTransport(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"device-status", "playback", "playback-control"})
	api.System = func() SystemStatus {
		return SystemStatus{
			Online: true, WiFi: WiFiStatus{Connected: true, Interface: "wlan0", IPv4: "192.168.249.99", QualityPercent: 70},
			Battery: BatteryStatus{Available: true, Percent: 50, Charging: false},
		}
	}
	for _, method := range []string{"device.info", "device.system", "device.display", "device.audio", "playback.status", "playback.queue"} {
		rec := sdkInvoke(t, api, manager, method, "{}")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", method, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "192.168.249.99") ||
			strings.Contains(rec.Body.String(), "wlan0") {
			t.Fatalf("network identifier leaked via %s: %s", method, rec.Body.String())
		}
	}
	for _, payload := range []string{
		`{"action":"poweroff"}`, `{"action":"next","unsafe":true}`,
		`{"action":22}`, `{}`,
	} {
		rec := sdkInvoke(t, api, manager, "playback.transport", payload)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("invalid transport %q: %d %s", payload, rec.Code, rec.Body.String())
		}
	}
	// A valid command goes through ExecuteTransport, not arbitrary core HTTP.
	// With no player configured, the safe dispatcher returns a conflict.
	rec := sdkInvoke(t, api, manager, "playback.transport", `{"action":"next"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("transport did not reach guarded dispatcher: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSDKPlaybackExtraPayloads(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"playback-control"})
	for _, tc := range []struct{ method, payload string }{
		{"playback.control", `{"action":"shutdown"}`},
		{"playback.control", `{"action":"play","url":"file:///etc/passwd"}`},
		{"playback.seek", `{"position_ms":-1}`},
		{"playback.seek", `{}`},
		{"playback.volume", `{"value":101}`},
		{"playback.volume", `{"value":-1}`},
		{"playback.select", `{"session":1,"index":100}`},
		{"playback.select", `{"session":1,"index":0,"folder_id":"unsafe"}`},
	} {
		rec := sdkInvoke(t, api, manager, tc.method, tc.payload)
		if rec.Code != 400 {
			t.Errorf("%s %s: %d", tc.method, tc.payload, rec.Code)
		}
	}
	for _, tc := range []struct{ method, payload string }{
		{"playback.control", `{"action":"pause"}`},
		{"playback.seek", `{"position_ms":0}`},
		{"playback.volume", `{"value":10}`},
		{"playback.select", `{"session":1,"index":0}`},
	} {
		rec := sdkInvoke(t, api, manager, tc.method, tc.payload)
		if rec.Code != 409 {
			t.Errorf("%s: %d %s", tc.method, rec.Code, rec.Body.String())
		}
	}
}

func TestSDKPlaybackAndLibraryWithSimulatedPlayer(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"playback-control", "playback", "media-library", "media-library-control", "device-status"})
	local, id := localTestAPI(t)
	api.Player, api.Library = local.Player, local.Library
	for _, tc := range []struct{ method, payload string }{
		{"device.metrics", `{}`},
		{"library.folders", `{"query":"books","limit":1}`},
		{"library.tracks", `{"folder_id":"` + id + `"}`},
		{"library.play", `{"folder_id":"` + id + `","index":0}`},
		{"playback.control", `{"action":"pause"}`},
		{"playback.control", `{"action":"play"}`},
		{"playback.volume", `{"value":100}`},
	} {
		rec := sdkInvoke(t, api, manager, tc.method, tc.payload)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", tc.method, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), local.Library.Root) {
			t.Fatal("SDK exposed raw media path")
		}
	}
	track := local.Library.Folders[0].Tracks[0]
	if track.IndexedRevision == "" {
		t.Fatal("missing indexed revision")
	}
	for _, tc := range []struct {
		trackID, rev string
		want         int
	}{
		{track.ID, track.IndexedRevision, 200},
		{strings.Repeat("0", 32), track.IndexedRevision, 409},
		{track.ID, strings.Repeat("0", 32), 409},
	} {
		payload := `{"folder_id":"` + id + `","index":0,"track_id":"` + tc.trackID + `","revision":"` + tc.rev + `"}`
		rec := sdkInvoke(t, api, manager, "library.play", payload)
		if rec.Code != tc.want {
			t.Fatalf("guarded playback: %d %s", rec.Code, rec.Body.String())
		}
	}
	// A rescan may reach the player after the API snapshot was obtained.
	// The controller must reject the stale reference under its own lock.
	stale := *local.Library
	stale.Folders = append([]library.Folder(nil), local.Library.Folders...)
	stale.Folders[0].Tracks = append([]library.Track(nil), stale.Folders[0].Tracks...)
	stale.Folders[0].Tracks[0].IndexedRevision = strings.Repeat("1", 32)
	api.Player.SetLibrary(&stale)
	recGuard := sdkInvoke(t, api, manager, "library.play", `{"folder_id":"`+id+`","index":0,"track_id":"`+track.ID+`","revision":"`+track.IndexedRevision+`"}`)
	if recGuard.Code != 409 {
		t.Fatalf("stale controller snapshot: %d %s", recGuard.Code, recGuard.Body.String())
	}
	api.Player.SetLibrary(local.Library)
	if api.Player.Status().Volume != 60 {
		t.Fatalf("volume cap bypassed: %d", api.Player.Status().Volume)
	}
	if api.Player.Status().State != "playing" {
		t.Fatal("play failed")
	}
	rec := sdkInvoke(t, api, manager, "playback.volume", `{"value":-5,"relative":true}`)
	if rec.Code != 200 || api.Player.Status().Volume != 55 {
		t.Fatal("relative volume failed")
	}
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.BlockedProviders = []string{"local-library"}
	if err = api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = api.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, payload string
		want            int
	}{
		{"playback.control", `{"action":"play"}`, 403},
		{"playback.seek", `{"position_ms":0}`, 403},
		{"library.play", `{"folder_id":"` + id + `"}`, 404},
		{"library.tracks", `{"folder_id":"` + id + `"}`, 404},
	} {
		rec = sdkInvoke(t, api, manager, tc.method, tc.payload)
		if rec.Code != tc.want {
			t.Errorf("%s: %d %s", tc.method, rec.Code, rec.Body.String())
		}
	}
	rec = sdkInvoke(t, api, manager, "library.folders", `{}`)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), id) {
		t.Fatal("blocked folder exposed")
	}
	rec = sdkInvoke(t, api, manager, "library.tracks", `{"folder_id":"../../etc/passwd"}`)
	if rec.Code != 400 {
		t.Fatal("path accepted")
	}
}
