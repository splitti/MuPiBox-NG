package server

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// fakeSystemAgent starts a one-shot fake mupibox-system-agent socket that
// records the request it received and replies with response.
func fakeSystemAgent(t *testing.T, response map[string]any) (*connectivity.Manager, chan map[string]any) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	received := make(chan map[string]any, 8)
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			func() {
				defer connection.Close()
				var request map[string]any
				_ = json.NewDecoder(connection).Decode(&request)
				received <- request
				_ = json.NewEncoder(connection).Encode(response)
			}()
		}
	}()
	return &connectivity.Manager{AgentSocket: socket}, received
}

func TestGetHostnameEndpoint(t *testing.T) {
	a := &API{}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/system/hostname", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	want, _ := os.Hostname()
	if resp["hostname"] != want {
		t.Fatalf("hostname=%q, want %q", resp["hostname"], want)
	}
}

func TestPutHostnameRejectsInvalidFormat(t *testing.T) {
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": true, "changed": true})
	a := &API{Connectivity: conn}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/hostname", `{"hostname":"-not valid-"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an invalid hostname, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPutHostnameUnavailableWithoutConnectivity(t *testing.T) {
	a := &API{}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/hostname", `{"hostname":"mupibox-demo"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPutHostnameSucceedsAndNeverRequestsReboot(t *testing.T) {
	conn, received := fakeSystemAgent(t, map[string]any{"ok": true, "changed": true})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	spotifyDir := t.TempDir()
	a := &API{Connectivity: conn, Store: db, SpotifyConfigDir: spotifyDir}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/hostname", `{"hostname":"mupibox-demo"}`)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["reboot_required"] != false {
		t.Fatalf("hostname change must never request a reboot, got %#v", resp)
	}
	if resp["changed"] != true || resp["hostname"] != "mupibox-demo" {
		t.Fatalf("unexpected response: %#v", resp)
	}
	// Two requests land on the fake agent: set-hostname, then (since
	// changed=true) spotify-restart -- only the first is asserted here.
	request := <-received
	if request["action"] != "set-hostname" || request["hostname"] != "mupibox-demo" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
	data, err := os.ReadFile(filepath.Join(spotifyDir, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `device_name: "mupibox-demo"`) {
		t.Fatalf("expected go-librespot config.yml to follow the new hostname, got:\n%s", data)
	}
}

func TestPutHostnameNoOpWhenUnchanged(t *testing.T) {
	conn, received := fakeSystemAgent(t, map[string]any{"ok": true, "changed": false})
	a := &API{Connectivity: conn}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/hostname", `{"hostname":"mupibox"}`)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["changed"] != false {
		t.Fatalf("expected changed=false for a no-op, got %#v", resp)
	}
	<-received // still calls the agent once to check/apply idempotently
}
