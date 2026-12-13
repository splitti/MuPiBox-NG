package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHomeAssistantMessageAppearsInUIState(t *testing.T) {
	a := &API{}
	h := a.Handler()

	post := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/message", strings.NewReader(`{"title":"Home Assistant","message":"Essen ist fertig","duration_ms":9000}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(post, req)
	if post.Code != http.StatusAccepted {
		t.Fatalf("POST /api/message = %d: %s", post.Code, post.Body.String())
	}

	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/ui-state", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET /api/ui-state = %d: %s", get.Code, get.Body.String())
	}
	var state uiStateResponse
	if err := json.Unmarshal(get.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Message == nil || state.Message.Message != "Essen ist fertig" || state.Message.Title != "Home Assistant" {
		t.Fatalf("unexpected UI message: %#v", state.Message)
	}
	if state.Message.DurationMS != 9000 || state.Message.ID == 0 {
		t.Fatalf("unexpected message metadata: %#v", state.Message)
	}
}

func TestHomeAssistantMessageValidationAndDurationClamp(t *testing.T) {
	a := &API{}
	h := a.Handler()

	empty := httptest.NewRecorder()
	emptyReq := httptest.NewRequest(http.MethodPost, "/api/message", strings.NewReader(`{"message":"   "}`))
	emptyReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(empty, emptyReq)
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty message = %d, want 400", empty.Code)
	}

	short := httptest.NewRecorder()
	shortReq := httptest.NewRequest(http.MethodPost, "/api/message", strings.NewReader(`{"message":"Hallo","duration_ms":1}`))
	shortReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(short, shortReq)
	if short.Code != http.StatusAccepted {
		t.Fatalf("short duration = %d: %s", short.Code, short.Body.String())
	}
	var state uiMessageState
	if err := json.Unmarshal(short.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.DurationMS != minUIMessageDurationMS {
		t.Fatalf("duration = %d, want %d", state.DurationMS, minUIMessageDurationMS)
	}
}

func TestProviderStatusEndpointWithoutStoreIsSafe(t *testing.T) {
	a := &API{}
	recorder := httptest.NewRecorder()
	a.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/providers/status", nil))
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != "{}" {
		t.Fatalf("GET /api/providers/status = %d %s", recorder.Code, recorder.Body.String())
	}
}

// The HA pairing code rides on the local UI's ui-state poll, but must never
// reach LAN peers or remote app calls (same rule as /api/ha/v1/pair/display).
func TestUIStateCarriesHAPairingOnlyForLoopback(t *testing.T) {
	a := &API{}
	h := a.Handler()
	a.haV1DisplayMessage("Home Assistant koppeln", "Code: 123456", time.Minute)

	get := func(remoteAddr string, remoteApp bool) uiStateResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/ui-state", nil)
		req.RemoteAddr = remoteAddr
		if remoteApp {
			req = req.WithContext(WithRemoteAppScope(req.Context(), "player"))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/ui-state = %d: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "123456") && (remoteApp || remoteAddr != "127.0.0.1:4000") {
			t.Fatalf("pairing code leaked to %s (remote app %v): %s", remoteAddr, remoteApp, rec.Body.String())
		}
		var state uiStateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state
	}

	if local := get("127.0.0.1:4000", false); local.HAPairing == nil || local.HAPairing.Message != "Code: 123456" {
		t.Fatalf("expected pairing display for the local UI, got %#v", local.HAPairing)
	}
	if lan := get("192.168.1.20:4000", false); lan.HAPairing != nil {
		t.Fatalf("LAN peer must not see the pairing display: %#v", lan.HAPairing)
	}
	if remote := get("127.0.0.1:1", true); remote.HAPairing != nil {
		t.Fatalf("remote app call must not see the pairing display: %#v", remote.HAPairing)
	}
	a.haV1ClearDisplay()
	if cleared := get("127.0.0.1:4000", false); cleared.HAPairing != nil {
		t.Fatalf("expected no pairing display after clear, got %#v", cleared.HAPairing)
	}
}
