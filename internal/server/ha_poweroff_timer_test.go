package server

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

func TestHAV1PoweroffTimerContractAndScopes(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Connectivity: &connectivity.Manager{}, HAV1: security}
	mux := http.NewServeMux()
	a.registerHomeAssistantV1Routes(mux)

	send := func(token, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/ha/v1/sleep_timer", bytes.NewBufferString(body))
		req.TLS = &tls.ConnectionState{}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var response map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return rec.Code, response
	}
	if code, _ := send("", "{\"minutes\":30}"); code != 401 {
		t.Fatalf("unpaired timer accepted: %d", code)
	}
	security.arm()
	id, pin, err := security.start("timer-client-1234", "Home Assistant", []string{"read", "control"})
	if err != nil {
		t.Fatal(err)
	}
	readToken, _, err := security.confirm(id, "timer-client-1234", pin)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := send(readToken, "{\"minutes\":30}"); code != 403 {
		t.Fatalf("control-only token accepted: %d", code)
	}
	security.lastStart = time.Now().Add(-4 * time.Second)
	security.arm()
	id, pin, err = security.start("timer-power-client", "Home Assistant", []string{"read", "power"})
	if err != nil {
		t.Fatal(err)
	}
	powerToken, _, err := security.confirm(id, "timer-power-client", pin)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"{}", "{\"minutes\":-1}", "{\"minutes\":721}", "{\"minutes\":2.5}", "{\"minutes\":\"30\"}", "{\"minutes\":null}", "{\"minutes\":1,\"other\":true}"} {
		if code, _ := send(powerToken, body); code != 400 {
			t.Errorf("invalid timer %s returned %d", body, code)
		}
	}
	code, body := send(powerToken, "{\"minutes\":30}")
	if code != 200 || body["success"] != true {
		t.Fatalf("start: %d %#v", code, body)
	}
	first, err := a.haPoweroffTimerStatusAt(time.Now())
	if err != nil || !first.Active || first.RemainingS < 1700 || first.RemainingS > 1800 {
		t.Fatalf("timer status: %+v %v", first, err)
	}
	if code, _ = send(powerToken, "{\"minutes\":45}"); code != 200 {
		t.Fatalf("replace: %d", code)
	}
	replaced, _ := a.haPoweroffTimerStatusAt(time.Now())
	if replaced.RemainingS < 2600 || replaced.RemainingS > 2700 {
		t.Fatalf("replace didn't take effect: %+v", replaced)
	}
	if code, _ = send(powerToken, "{\"minutes\":0}"); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	stopped, _ := a.haPoweroffTimerStatusAt(time.Now())
	if stopped.Active || stopped.EndsAt != nil || stopped.RemainingS != 0 {
		t.Fatalf("stopped timer: %+v", stopped)
	}
	if code, _ = send(powerToken, "{\"minutes\":0}"); code != 200 {
		t.Fatalf("idempotent stop: %d", code)
	}
}

func TestHAV1TimerRefusesPlaintext(t *testing.T) {
	a := &API{}
	mux := http.NewServeMux()
	a.registerHomeAssistantV1Routes(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/ha/v1/sleep_timer", nil)
	result := httptest.NewRecorder()
	mux.ServeHTTP(result, request)
	if result.Code != 426 {
		t.Fatalf("HTTP timer accepted: %d", result.Code)
	}
}

func TestHAPoweroffTimerReplacementGetsUniqueRevision(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, Connectivity: &connectivity.Manager{}}
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	if _, err := a.haSetPoweroffTimer(30, now); err != nil {
		t.Fatal(err)
	}
	first, err := db.LoadPoweroffTimer()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.haSetPoweroffTimer(30, now); err != nil {
		t.Fatal(err)
	}
	second, err := db.LoadPoweroffTimer()
	if err != nil {
		t.Fatal(err)
	}
	if first.EndsAt != second.EndsAt || first.Revision == "" || second.Revision == "" || first.Revision == second.Revision {
		t.Fatalf("same-second replacement not distinguishable: first=%+v second=%+v", first, second)
	}
}

func TestHAPoweroffTimerIsDiscardedWhenPoweroffCannotBeScheduled(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	missingAgent := filepath.Join(t.TempDir(), "no-agent.sock")
	a := &API{Store: db, Connectivity: &connectivity.Manager{AgentSocket: missingAgent}}
	if _, err := a.haSetPoweroffTimer(1, time.Now().Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	state, err := db.LoadPoweroffTimer()
	if err != nil || state.EndsAt == "" {
		t.Fatalf("timer not armed: %+v %v", state, err)
	}
	a.fireHAPoweroffTimer(state.EndsAt, state.Revision)
	after, err := db.LoadPoweroffTimer()
	if err != nil {
		t.Fatal(err)
	}
	if after.EndsAt != "" {
		t.Fatalf("expired timer must not stay armed after a failed poweroff (it refires every 2 s): %+v", after)
	}
	if a.haPoweroffTimerFiring {
		t.Fatal("firing flag must be released")
	}
}
