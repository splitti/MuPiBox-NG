package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"mupibox/internal/store"
)

// Switching the OnOff SHIM on asks the system agent for its boot config
// block and reports the restart it needs; together with a MuPiHAT it is
// refused.
func TestOnOffShimSettingConfiguresTheAgent(t *testing.T) {
	conn, requests := fakeSystemAgent(t, map[string]any{"ok": true, "changed": true, "data": `{"config_path":"/boot/firmware/config.txt","lines":[]}`})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	current, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	})
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	put := func(v store.BoxSettings) (int, map[string]any) {
		body, _ := json.Marshal(v)
		w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/settings", string(body))
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	next := current
	next.OnOffShim.Enabled = true
	code, out := put(next)
	if code != http.StatusOK {
		t.Fatalf("enable: %d %v", code, out)
	}
	if request := <-requests; request["action"] != "onoff-shim" || request["enabled"] != true {
		t.Fatalf("agent request %v", request)
	}
	restart, _ := out["restart_required"].([]any)
	if !slices.Contains(restart, any("onoff_shim.enabled")) {
		t.Fatalf("restart_required %v", out["restart_required"])
	}

	both := next
	both.MuPiHAT.Enabled = true
	if code, out := put(both); code != http.StatusBadRequest {
		t.Fatalf("SHIM and MuPiHAT together: %d %v", code, out)
	}
}

// GET /api/admin/onoff-shim reports the setting and the two config.txt lines
// (missing on a host without a boot config, like this test-host).
func TestOnOffShimStatusEndpoint(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark", OnOffShim: store.OnOffShimSettings{Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/onoff-shim", "")
	var status onOffShimStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if !status.Enabled || len(status.Lines) != 2 {
		t.Fatalf("status %+v", status)
	}
	if mupihatCoreConfigPath() == "" && (status.Configured || status.RebootRequired || status.Active) {
		t.Fatalf("without a boot config nothing is configured: %+v", status)
	}
}
