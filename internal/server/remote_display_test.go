package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func remoteDisplayTestMux(a *API) *http.ServeMux {
	mux := http.NewServeMux()
	a.registerRemoteDisplayRoutes(mux)
	return mux
}

func TestRemoteDisplayEnableRequiresConfiguredAdminPassword(t *testing.T) {
	conn, _ := fakeSystemAgent(t, map[string]any{
		"ok":   true,
		"data": `{"enabled":true,"frame_ready":false,"touch_available":true,"width":800,"height":480,"fps":4}`,
	})
	a := &API{Connectivity: conn}
	req := httptest.NewRequest(http.MethodPut, "/api/admin/remote-display", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	remoteDisplayTestMux(a).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
func TestRemoteDisplayEnableUsesFifteenMinuteSession(t *testing.T) {
	conn, received := fakeSystemAgent(t, map[string]any{
		"ok":   true,
		"data": `{"enabled":true,"frame_ready":false,"touch_available":true,"width":800,"height":480,"fps":4}`,
	})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hash, err := hashAdminPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	req := httptest.NewRequest(http.MethodPut, "/api/admin/remote-display", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	remoteDisplayTestMux(a).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	request := <-received
	if request["action"] != "remote-display" || request["enabled"] != true {
		t.Fatalf("unexpected agent request: %#v", request)
	}
	if request["duration_seconds"] != float64(900) {
		t.Fatalf("duration_seconds=%v, want 900", request["duration_seconds"])
	}
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["enabled"] != true || status["requires_password"] != false {
		t.Fatalf("unexpected response: %#v", status)
	}
}

func TestRemoteDisplayFrameUsesPersistentAgentCapture(t *testing.T) {
	fixture := []byte{0xff, 0xd8, 'j', 'p', 'e', 'g', 0xff, 0xd9}
	conn, received := fakeSystemAgent(t, map[string]any{
		"ok":   true,
		"data": base64.StdEncoding.EncodeToString(fixture),
	})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hash, err := hashAdminPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	req := httptest.NewRequest(http.MethodGet, "/api/admin/remote-display/frame", nil)
	rec := httptest.NewRecorder()
	remoteDisplayTestMux(a).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("content type=%q, want image/jpeg", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), fixture) {
		t.Fatalf("unexpected frame bytes: %x", rec.Body.Bytes())
	}
	request := <-received
	if request["action"] != "remote-display-frame" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}
