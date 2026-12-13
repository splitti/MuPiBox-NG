package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestHAAppTimeState(t *testing.T) {
	status := ParentalControlStatus{Enabled: true, GameLimitsEnabled: true, GameLimitMinutes: 30, GameSecondsToday: 1800, GameRemainingSeconds: 0}
	state := haAppTimeState(status)
	if state["limit_active"] != true || state["remaining_seconds_today"] != int64(0) {
		t.Fatalf("exhausted limit: %#v", state)
	}
	status.GameLimitMinutes = 0
	state = haAppTimeState(status)
	if state["limit_active"] != false || state["remaining_seconds_today"] != nil {
		t.Fatalf("unlimited: %#v", state)
	}
}

func TestHAAppTimeRequiresSeparateScope(t *testing.T) {
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	security.arm()
	id, code, err := security.start("client-read-only", "HA", []string{"read", "control"})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := security.confirm(id, "client-read-only", code)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{HAV1: security}
	mux := http.NewServeMux()
	a.registerHAAppTimeRoutes(mux)
	for _, tc := range []struct {
		url   string
		token string
		want  int
	}{
		{"http://box/api/ha/v1/parental/app-time/action", token, 426},
		{"https://box/api/ha/v1/parental/app-time/action", "", 401},
		{"https://box/api/ha/v1/parental/app-time/action", token, 403},
	} {
		req := httptest.NewRequest("POST", tc.url, strings.NewReader(`{"action":"extend_games_today","minutes":15}`))
		req.Header.Set("Content-Type", "application/json")
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("status = %d, want %d", rec.Code, tc.want)
		}
	}
}

func TestHAScreenshotBlockedDuringPairing(t *testing.T) {
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	security.arm()
	id, code, err := security.start("reader-client", "HA", []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := security.confirm(id, "reader-client", code)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{HAV1: security}
	mux := http.NewServeMux()
	a.registerHomeAssistantV1Routes(mux)
	a.haV1DisplayMessage("Home Assistant koppeln", "test pairing display", time.Minute)
	req := httptest.NewRequest("GET", "https://box/api/ha/v1/screenshot", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("screenshot status = %d, want 409", rec.Code)
	}
	// A pending challenge is protected even before its display is published.
	a.haV1ClearDisplay()
	security.mu.Lock()
	security.lastStart = time.Time{}
	security.mu.Unlock()
	security.arm()
	if _, _, err := security.start("second-client", "HA", []string{"read", "parental_control"}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("pending screenshot status = %d, want 409", rec.Code)
	}
}

func TestHAAppTimeWeekdaySettings(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testBoxSettings()
	cfg.ParentalControl.GameLimitsMinutes = map[string]int{"mon": 30, "tue": 45}
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	security.arm()
	id, code, err := security.start("client-parent", "HA", []string{"read", "control", "parental_settings"})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := security.confirm(id, "client-parent", code)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{HAV1: security, Store: db}
	mux := http.NewServeMux()
	a.registerHAAppTimeRoutes(mux)
	// The older temporary-bonus permission must never authorize permanent settings.
	security.mu.Lock()
	security.lastStart = time.Time{}
	security.mu.Unlock()
	security.arm()
	bonusID, bonusCode, err := security.start("bonus-client", "HA", []string{"read", "control", "parental_control"})
	if err != nil {
		t.Fatal(err)
	}
	bonusToken, _, err := security.confirm(bonusID, "bonus-client", bonusCode)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		url, token string
		want       int
	}{
		{"https://box/api/ha/v1/parental/app-time/settings", "", 401},
		{"https://box/api/ha/v1/parental/app-time/settings", bonusToken, 403},
		{"http://box/api/ha/v1/parental/app-time/settings", token, 426},
	} {
		req := httptest.NewRequest("POST", tc.url, strings.NewReader(`{"weekday":"mon","minutes":0}`))
		req.Header.Set("Content-Type", "application/json")
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("status %d, want %d", rec.Code, tc.want)
		}
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"weekday":"today","minutes":30}`, 400},
		{`{"weekday":"mon","minutes":null}`, 400},
		{`{"weekday":"mon"}`, 400},
		{`{"weekday":"mon","minutes":1441}`, 400},
		{`{"weekday":"mon","minutes":15,"enabled":true}`, 400},
		{`{"weekday":"mon","minutes":0}`, 200},
	} {
		req := httptest.NewRequest("POST", "https://box/api/ha/v1/parental/app-time/settings", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: %d want %d", tc.body, rec.Code, tc.want)
		}
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	limits := haAppTimeSettings(settings.ParentalControl)["limits_minutes"].(map[string]int)
	if len(limits) != 7 || limits["mon"] != 0 || limits["tue"] != 45 {
		t.Fatalf("unexpected limits %v", limits)
	}
}
