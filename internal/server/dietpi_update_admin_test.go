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

func dietPiTestPaths(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldCurrent, oldAvailable, oldState := dietPiVersionPath, dietPiAvailablePath, dietPiUpdateStateDirectory
	dietPiVersionPath = filepath.Join(dir, "version")
	dietPiAvailablePath = filepath.Join(dir, "available")
	dietPiUpdateStateDirectory = filepath.Join(dir, "updates")
	t.Cleanup(func() {
		dietPiVersionPath, dietPiAvailablePath, dietPiUpdateStateDirectory = oldCurrent, oldAvailable, oldState
	})
	if err := os.MkdirAll(dietPiUpdateStateDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dietPiVersionPath, []byte("G_DIETPI_VERSION_CORE=10\nG_DIETPI_VERSION_SUB=7\nG_DIETPI_VERSION_RC=2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dietPiAvailablePath, []byte("10.8.2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDietPiInstalledAndCachedVersion(t *testing.T) {
	dietPiTestPaths(t)
	if v := installedDietPiVersion(); v != "10.7.2" {
		t.Fatalf("version: %s", v)
	}
	if v := cachedDietPiAvailableVersion(); v != "10.8.2" {
		t.Fatalf("available: %s", v)
	}
	if !newerDietPiVersion("10.7.2", "10.8.2") || newerDietPiVersion("10.10.0", "10.8.2") || newerDietPiVersion("10.8.2", "10.8.2") {
		t.Fatal("version ordering incorrect")
	}
	if err := os.WriteFile(dietPiAvailablePath, []byte("curl something\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if cachedDietPiAvailableVersion() != "" {
		t.Fatal("unsafe version accepted")
	}
}

func TestDietPiUpdateStateAndBoundedLog(t *testing.T) {
	dietPiTestPaths(t)
	status := dietPiUpdateJob{Mode: "check", State: "running", UpdatedAt: time.Now().Unix()}
	raw, _ := json.Marshal(status)
	if err := os.WriteFile(filepath.Join(dietPiUpdateStateDirectory, "status.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dietPiUpdateStateDirectory, "dietpi.log"), []byte(strings.Repeat("x", 40000)), 0600); err != nil {
		t.Fatal(err)
	}
	job, err := readDietPiUpdateJob()
	if err != nil || job.State != "running" {
		t.Fatalf("state %+v err %v", job, err)
	}
	if len(readDietPiUpdateLog()) > 24*1024 {
		t.Fatal("log response not bounded")
	}
}

func TestDietPiOperationsRequireAdminPasswordAndSession(t *testing.T) {
	dietPiTestPaths(t)
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/system/dietpi", ""},
		{http.MethodPost, "/api/admin/system/dietpi/start", `{"mode":"install"}`},
	} {
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusConflict {
			t.Fatalf("unprotected %s: %d (%s)", tc.path, response.Code, response.Body.String())
		}
	}
	session := adminSessionForTest(t, handler)
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"mode":"not-a-mode"}`, http.StatusBadRequest},
		{`{"mode":"check"}`, http.StatusServiceUnavailable},
		{`{"mode":"install"}`, http.StatusServiceUnavailable},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/admin/system/dietpi/start", strings.NewReader(tc.body))
		request.AddCookie(session)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tc.code {
			t.Fatalf("%s got %d want %d: %s", tc.body, response.Code, tc.code, response.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/admin/system/dietpi", nil)
	request.AddCookie(session)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("read status %d: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"update_available":true`) {
		t.Fatalf("missing available update: %s", response.Body.String())
	}
}

// DietPi writes its new version before it finishes patching and restarting
// services. A newer version number alone is NOT a completed update.
func TestDietPiUpdateRemainsRunningUntilOfficialUpdaterExits(t *testing.T) {
	dietPiTestPaths(t)
	if err := os.WriteFile(dietPiVersionPath, []byte("G_DIETPI_VERSION_CORE=10\nG_DIETPI_VERSION_SUB=8\nG_DIETPI_VERSION_RC=2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	job := dietPiUpdateJob{Mode: "install", State: "running", Step: "Applying incremental patches", UpdatedAt: time.Now().Unix(), TargetVersion: "10.8.2"}
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dietPiUpdateStateDirectory, "status.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	actual, err := readDietPiUpdateJob()
	if err != nil || actual == nil || actual.State != "running" {
		t.Fatalf("premature completion: %+v, %v", actual, err)
	}
}
