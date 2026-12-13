package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHAMaintenanceJob(t *testing.T) {
	var m haMaintenance
	done := make(chan struct{})
	if !m.start("refresh_library", func() error { <-done; return errors.New("private error") }) {
		t.Fatal("first job rejected")
	}
	if m.start("restart_ui", func() error { return nil }) || m.start("refresh_library", func() error { return nil }) {
		t.Fatal("parallel job accepted")
	}
	if m.snapshot()["refresh_library"].State != "running" {
		t.Fatal("not running")
	}
	close(done)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && m.snapshot()["refresh_library"].State == "running" {
		time.Sleep(time.Millisecond)
	}
	if m.snapshot()["refresh_library"].State != "failed" {
		t.Fatal("failed job not reported")
	}
	if m.start("refresh_library", func() error { return nil }) {
		t.Fatal("cooldown bypass")
	}
}
func TestHAMaintenanceScopes(t *testing.T) {
	a, _ := localTestAPI(t)
	var err error
	a.HAV1, err = NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	token := func(id string, scopes []string) string {
		a.HAV1.lastStart = time.Time{}
		a.HAV1.arm()
		p, c, e := a.HAV1.start(id, "test", scopes)
		if e != nil {
			t.Fatal(e)
		}
		tok, _, e := a.HAV1.confirm(p, id, c)
		if e != nil {
			t.Fatal(e)
		}
		return tok
	}
	reader := token("maintenance-reader", []string{"read", "control", "power"})
	refresher := token("maintenance-refresh", []string{"read", "library_refresh"})
	ui := token("maintenance-ui", []string{"read", "ui_restart"})
	mux := http.NewServeMux()
	a.registerHAMaintenanceRoutes(mux)
	call := func(proto, body, tok string) int {
		r := httptest.NewRequest("POST", proto+"://box/api/ha/v1/maintenance", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	restart := `{"action":"restart_ui"}`
	refresh := `{"action":"refresh_library"}`
	for _, tc := range []struct {
		proto, body, token string
		want               int
	}{{"http", restart, ui, 426}, {"https", restart, "", 401}, {"https", restart, reader, 403}, {"https", refresh, reader, 403}, {"https", restart, refresher, 403}, {"https", refresh, ui, 403}, {"https", `{"action":"restart_ui","cmd":"sh"}`, ui, 400}, {"https", `{"action":"reboot"}`, ui, 400}} {
		if got := call(tc.proto, tc.body, tc.token); got != tc.want {
			t.Fatalf("%s got %d want %d", tc.body, got, tc.want)
		}
	}
	if got := call("https", restart, ui); got != 202 {
		t.Fatalf("restart %d", got)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && a.haMaintenance.snapshot()["restart_ui"].State == "running" {
		time.Sleep(time.Millisecond)
	}
	if a.uiRestartGeneration.Load() != 1 || a.haMaintenance.snapshot()["restart_ui"].State != "succeeded" {
		t.Fatal("restart not dispatched")
	}
	if got := call("https", restart, ui); got != 409 {
		t.Fatalf("repeat %d", got)
	}
	if got := call("https", refresh, refresher); got != 202 {
		t.Fatalf("refresh %d", got)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.haMaintenance.snapshot()["refresh_library"].State == "running" {
		time.Sleep(time.Millisecond)
	}
	if a.haMaintenance.snapshot()["refresh_library"].State != "succeeded" {
		t.Fatal("refresh failed")
	}
}
