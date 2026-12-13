package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestCameraPreflightRejectsUnknownDevicePaths(t *testing.T) {
	for _, id := range []string{"../../video0", "video0/../../passwd", "camera0", "video1000", ""} {
		if pluginCameraReadable(id) {
			t.Fatalf("accepted device path %q", id)
		}
	}
}

func TestPluginPrerequisiteRoutesRequireAuthenticatedAdmin(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		return res
	}
	const base = "/api/admin/plugin-apps/prerequisites"
	if r := call("GET", base, "", nil); r.Code == 200 {
		t.Fatal("anonymous preflight allowed without password")
	}
	if r := call("POST", base+"/camera/permissions", "", nil); r.Code == 202 {
		t.Fatal("anonymous privilege action allowed")
	}
	if r := call("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin-pass1"}`, nil); r.Code != 200 {
		t.Fatalf("set password: %d %s", r.Code, r.Body)
	}
	if r := call("GET", base, "", nil); r.Code != 401 {
		t.Fatalf("anonymous preflight: %d", r.Code)
	}
	if r := call("POST", base+"/webengine/install", "", nil); r.Code != 401 {
		t.Fatalf("anonymous install: %d", r.Code)
	}
	if r := call("POST", base+"/camera/permissions", "", nil); r.Code != 401 {
		t.Fatalf("anonymous camera repair: %d", r.Code)
	}
	login := call("POST", "/api/admin/login", `{"password":"secure-admin-pass1"}`, nil)
	if login.Code != 200 {
		t.Fatalf("login: %d %s", login.Code, login.Body)
	}
	var cookie *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no Admin cookie")
	}
	result := call("GET", base, "", cookie)
	if result.Code != 200 {
		t.Fatalf("preflight: %d %s", result.Code, result.Body)
	}
	if result.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("preflight must not be cached")
	}
	var decoded pluginPrerequisiteStatus
	if err := json.Unmarshal(result.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.WebEngine.Package != pluginWebEnginePackage {
		t.Fatal("wrong package or missing preflight data")
	}
	if r := call("POST", base+"/camera/permissions", "", cookie); r.Code != 503 {
		t.Fatalf("missing agent: %d %s", r.Code, r.Body)
	}
}
