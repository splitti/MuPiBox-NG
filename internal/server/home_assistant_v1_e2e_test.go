package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestHAV1LivePairControlAndRevocation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lib := &library.Library{}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Player: player, HAV1: security, Version: "test"}
	srv := httptest.NewTLSServer(a.Handler())
	defer srv.Close()
	client := srv.Client()
	call := func(method, path, body, token string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var payload map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, payload
	}
	if status, _ := call("GET", "/api/ha/v1/info", "", ""); status != 401 {
		t.Fatalf("unauthorized info %d", status)
	}
	if status, _ := call("POST", "/api/ha/v1/pair/start", `{"client_name":"Home Assistant","client_id":"client-unique-123","requested_scopes":["read","control"]}`, ""); status != 403 {
		t.Fatalf("pairing without local approval %d", status)
	}
	security.arm()
	status, started := call("POST", "/api/ha/v1/pair/start", `{"client_name":"Home Assistant","client_id":"client-unique-123","requested_scopes":["read","control"]}`, "")
	if status != 200 {
		t.Fatalf("pairing start HTTP %d: %v", status, started)
	}
	message := a.haV1CurrentDisplay()
	if ordinary := a.currentUIMessage(); ordinary != nil && strings.Contains(ordinary.Message, "Code: ") {
		t.Fatal("pairing code leaked to general notifications")
	}
	if message == nil || !strings.HasPrefix(message.Message, "Code: ") {
		t.Fatalf("code not on local display")
	}
	code := strings.Fields(message.Message)[1]
	if strings.Contains(strings.TrimSpace(strings.ReplaceAll(message.Message, code, "")), "no code") {
		t.Fatal("invalid message")
	}
	if strings.Contains(strings.TrimSpace(strings.ReplaceAll(jsonString(started), "", "")), code) {
		t.Fatal("code leaked in pairing response")
	}
	confirmBody, _ := json.Marshal(map[string]any{"pairing_id": started["pairing_id"], "client_id": "client-unique-123", "code": code})
	status, confirmed := call("POST", "/api/ha/v1/pair/confirm", string(confirmBody), "")
	if status != 200 {
		t.Fatalf("confirm HTTP %d: %v", status, confirmed)
	}
	if a.haV1CurrentDisplay() != nil {
		t.Fatal("pairing overlay remained after successful confirmation")
	}
	token, _ := confirmed["access_token"].(string)
	if len(token) != 64 || confirmed["device_id"] == "" {
		t.Fatal("missing stable identity or token")
	}
	if status, info := call("GET", "/api/ha/v1/info", "", token); status != 200 || info["generation"] != "ng" {
		t.Fatalf("info %d: %v", status, info)
	}
	a.powerState.setUIStage("awake")
	status, state := call("GET", "/api/ha/v1/state", "", token)
	if status != 200 {
		t.Fatalf("state HTTP %d", status)
	}
	if device, _ := state["device"].(map[string]any); device["power_state"] != "in_use" {
		t.Fatalf("state must report the operating state for Home Assistant: %v", state["device"])
	}
	if status, _ := call("POST", "/api/ha/v1/control", `{"command":"set_volume","value":42}`, token); status != 200 {
		t.Fatalf("control HTTP %d", status)
	}
	_, state = call("GET", "/api/ha/v1/state", "", token)
	if playback, _ := state["playback"].(map[string]any); playback["volume"] != float64(42) {
		t.Fatalf("volume 42 is reported as %v", state["playback"])
	}
	if status, _ := call("POST", "/api/ha/v1/control", `{"command":"restart"}`, token); status != 422 {
		t.Fatalf("unsupported privileged command HTTP %d", status)
	}
	if status, _ := call("POST", "/api/ha/v1/pair/revoke", `{"client_id":"client-unique-123"}`, token); status != 200 {
		t.Fatalf("revoke HTTP %d", status)
	}
	if status, _ := call("GET", "/api/ha/v1/state", "", token); status != 401 {
		t.Fatalf("revoked token accepted: %d", status)
	}
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }
