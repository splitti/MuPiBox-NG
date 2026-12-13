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
)

func TestOSPackageStateIsSeparateFromReleaseUpdater(t *testing.T) {
	old := osPackageStateDirectory
	osPackageStateDirectory = t.TempDir()
	t.Cleanup(func() { osPackageStateDirectory = old })
	status := osPackageJob{Mode: "check", State: "ready", Step: "Paketprüfung abgeschlossen"}
	preview := osPackagePreview{CheckedAt: time.Now().Unix(), Upgrade: osPackagePlan{Count: 3}, FullUpgrade: osPackagePlan{Count: 5, RemoveCount: 1}}
	for name, value := range map[string]any{"status.json": status, "preview.json": preview} {
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(osPackageStateDirectory, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(osPackageStateDirectory, "apt.log"), []byte(strings.Repeat("a", 40000)), 0600); err != nil {
		t.Fatal(err)
	}
	job, got, err := getOSPackageState()
	if err != nil || job.State != "ready" || got.Upgrade.Count != 3 || got.FullUpgrade.RemoveCount != 1 {
		t.Fatalf("job=%+v preview=%+v err=%v", job, got, err)
	}
	if len(readOSPackageLog()) > 24*1024 {
		t.Fatal("APT log response not bounded")
	}
}

func TestOSPackageOperationsRequireAdminPassword(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/system/os-packages", ""},
		{http.MethodPost, "/api/admin/system/os-packages/start", `{"mode":"check"}`},
		{http.MethodPost, "/api/admin/system/os-packages/start", `{"mode":"rm -rf /"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s %s: status %d, body %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestOSPackageModesRequireRealAdminSession(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/api/admin/system/os-packages/start", `{"mode":"sudo sh"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/admin/system/os-packages/start", `{"mode":"check"}`, http.StatusServiceUnavailable},
		{http.MethodGet, "/api/admin/system/os-packages", "", http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.AddCookie(session)
		if tc.method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s %s: got %d want %d: %s", tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}
