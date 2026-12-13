package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestGetTimezoneEndpoint(t *testing.T) {
	a := &API{}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/system/timezone", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Timezone  string   `json:"timezone"`
		Timezones []string `json:"timezones"`
		LocalTime string   `json:"local_time"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Timezone == "" || resp.LocalTime == "" {
		t.Fatalf("incomplete timezone response: %#v", resp)
	}
	found := false
	for _, zone := range resp.Timezones {
		if zone == resp.Timezone {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("current timezone %q missing from choices", resp.Timezone)
	}
}

func TestPutTimezoneRejectsUnknownZone(t *testing.T) {
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": true, "changed": true})
	a := &API{Connectivity: conn}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/timezone", `{"timezone":"Not/AZone"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPutTimezoneUsesSystemAgent(t *testing.T) {
	conn, received := fakeSystemAgent(t, map[string]any{"ok": true, "changed": true})
	a := &API{Connectivity: conn}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/system/timezone", `{"timezone":"Europe/Berlin"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["timezone"] != "Europe/Berlin" || resp["changed"] != true {
		t.Fatalf("unexpected response: %#v", resp)
	}
	if local, _ := resp["local_time"].(string); !strings.Contains(local, "T") {
		t.Fatalf("unexpected local time: %#v", resp["local_time"])
	}
	request := <-received
	if request["action"] != "set-timezone" || request["timezone"] != "Europe/Berlin" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}
