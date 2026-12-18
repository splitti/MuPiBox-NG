package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/debuglog"
)

func TestUpdateLogResult(t *testing.T) {
	for want, lines := range map[string][]string{
		"confirmed":   {"update: reboot_pending (running) update installed", "2026/10/10 10:32:00 boot-confirm: result=confirmed candidate=0.1.0-test.14"},
		"rolled_back": {"boot-confirm: result=retry_scheduled", "boot-confirm: result=rolled_back from=x to=y"},
		"failed":      {"update: downloading (failed) downloading x ERROR: checksum mismatch", "2026-10-10T10:31:00+02:00 update wrapper finished (exit 1)"},
		"running":     {"update: reboot_pending (running) update installed", "update wrapper finished (exit 0)"},
		"unknown":     {"update to 0.1.0-test.14 (channel test)"},
	} {
		if got := updateLogResult(lines); got != want {
			t.Errorf("%v: %q, want %q", lines, got, want)
		}
	}
	// Boot recovery results: a restored rollback is closed on the next
	// boot, an unhealthy previous release is not a clean rollback.
	for _, tc := range []struct {
		want  string
		lines []string
	}{
		{"running", []string{"boot-confirm: result=rollback_restored from=x to=y reboot=ok"}},
		{"rolled_back", []string{"boot-confirm: result=rollback_restored", "boot-confirm: result=rolled_back from=x to=y reboot=not_needed"}},
		{"failed", []string{"boot-confirm: result=rollback_restored", "boot-confirm: result=rolled_back_unhealthy from=x to=y"}},
		{"failed", []string{"boot-confirm: result=rollback_restored", "boot-confirm: result=rolled_back_unverified from=x to=y"}},
		{"retry", []string{"boot-confirm: result=rollback_retry_scheduled from=x to=y"}},
		{"retry", []string{"boot-confirm: result=rollback_scheduled candidate=x"}},
		{"failed", []string{"boot-confirm: result=rollback_waiting reason=no space"}},
		{"failed", []string{"boot-confirm: result=marker_unreadable"}},
	} {
		lines, want := tc.lines, tc.want
		if got := updateLogResult(lines); got != want {
			t.Errorf("%v: %q, want %q", lines, got, want)
		}
	}
}

func TestUpdateLogRoutes(t *testing.T) {
	dir := t.TempDir()
	old := updateLogDir
	updateLogDir = dir
	t.Cleanup(func() { updateLogDir = old })
	os.WriteFile(filepath.Join(dir, "20261009-200000-0.1.0-test.13.log"), []byte("update wrapper finished (exit 1)\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "20261010-103102-0.1.0-test.14.log"), []byte("wpa psk=geheim\nboot-confirm: result=confirmed\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "current"), []byte("20261010-103102-0.1.0-test.14.log\n"), 0o640)

	mux := http.NewServeMux()
	(&API{}).registerLogRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/logs/updates", nil))
	var list struct{ Logs []updateLogInfo }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Logs) != 2 {
		t.Fatalf("%s %v", rec.Body, err)
	}
	if list.Logs[0].Version != "0.1.0-test.14" || list.Logs[0].Result != "confirmed" || list.Logs[1].Result != "failed" {
		t.Fatalf("%+v", list.Logs)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/logs/updates/20261010-103102-0.1.0-test.14.log", nil))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "geheim") || !strings.Contains(rec.Body.String(), "psk=***") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, name := range []string{"..%2F..%2Fetc%2Fpasswd", "current", "x.log"} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/logs/updates/"+name, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
}

func TestDebugLogRouteSwitchesAndPersists(t *testing.T) {
	old := debugLogUntilPath
	debugLogUntilPath = filepath.Join(t.TempDir(), "debug-log-until")
	t.Cleanup(func() { debugLogUntilPath = old; debuglog.SetUntil(time.Time{}) })
	mux := http.NewServeMux()
	(&API{}).registerLogRoutes(mux)
	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", "/api/admin/logs/debug", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := put(`{"hours":5}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("hours 5: %d", rec.Code)
	}
	if rec := put(`{"hours":4}`); rec.Code != http.StatusOK || !debuglog.Enabled() {
		t.Fatalf("hours 4: %d %s", rec.Code, rec.Body)
	}
	debuglog.SetUntil(time.Time{})
	loadDebugLogUntil()
	if until := debuglog.Until(); until.Before(time.Now().Add(3*time.Hour)) || until.After(time.Now().Add(4*time.Hour)) {
		t.Fatalf("reloaded deadline %v", until)
	}
	if rec := put(`{"hours":0}`); rec.Code != http.StatusOK || debuglog.Enabled() {
		t.Fatalf("hours 0: %d", rec.Code)
	}
	if _, err := os.Stat(debugLogUntilPath); !os.IsNotExist(err) {
		t.Fatalf("deadline file kept: %v", err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/logs/settings", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"journal_error"`) {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
}
