package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func examplePluginPayload(t *testing.T, permissions ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	declared := `["storage","controller"]`
	if len(permissions) > 0 {
		declared = permissions[0]
	}
	files := map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.tictactoe","name":"Tic Tac Toe","version":"0.1.0","runtime":"web","entry":"index.html","permissions":` + declared + `}`,
		"index.html":    "<!doctype html><html><head></head><body><script src=\"./app.js\"></script></body></html>",
		"app.js":        "window.wasStarted=true",
	}
	for name, body := range files {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(body)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func TestPluginAppRoutesSecureLifecycle(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, url string, body []byte, cookie *http.Cookie, ctype string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	pkg := examplePluginPayload(t)
	// Installing packages before an Admin password exists must be refused.
	if r := call("POST", "/api/admin/plugin-apps/inspect", pkg, nil, "application/octet-stream"); r.Code != 409 {
		t.Fatalf("missing admin password returned %d: %s", r.Code, r.Body.String())
	}
	r := call("PUT", "/api/admin/password", []byte(`{"current_password":"","new_password":"secure-admin-pass1"}`), nil, "application/json")
	if r.Code != 200 {
		t.Fatalf("set password: %d %s", r.Code, r.Body.String())
	}
	if r = call("GET", "/api/admin/plugin-apps", nil, nil, ""); r.Code != 401 {
		t.Fatalf("unauthorized list: %d", r.Code)
	}
	r = call("POST", "/api/admin/login", []byte(`{"password":"secure-admin-pass1"}`), nil, "application/json")
	if r.Code != 200 {
		t.Fatalf("login: %d %s", r.Code, r.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no admin cookie")
	}
	if r = call("POST", "/api/admin/plugin-apps/inspect", pkg, cookie, "application/octet-stream"); r.Code != 200 {
		t.Fatalf("inspect: %d %s", r.Code, r.Body.String())
	}
	if r = call("GET", "/plugin-apps/play?id=community.tictactoe", nil, nil, ""); r.Code != 403 {
		t.Fatalf("unprotected runner: %d", r.Code)
	}
	postPackage := func(blob []byte, perms string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		file, err := mw.CreateFormFile("package", "tic-tac-toe.mupiapp")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(blob); err != nil {
			t.Fatal(err)
		}
		if err = mw.WriteField("approved_permissions", perms); err != nil {
			t.Fatal(err)
		}
		if err = mw.Close(); err != nil {
			t.Fatal(err)
		}
		return call("POST", "/api/admin/plugin-apps/install", body.Bytes(), cookie, mw.FormDataContentType())
	}
	// The exact FotoSpaß typo must fail before the confirmation/installation
	// process can leave anything behind or report HTTP 201.
	bad := examplePluginPayload(t, `["camera","photos"]`)
	if r = call("POST", "/api/admin/plugin-apps/inspect", bad, cookie, "application/octet-stream"); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), `\"photos\"`) || !strings.Contains(r.Body.String(), "photo-save") {
		t.Fatalf("invalid developer preflight: %d %s", r.Code, r.Body.String())
	}
	if r = postPackage(bad, `["camera","photos"]`); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "photos") {
		t.Fatalf("invalid developer installation: %d %s", r.Code, r.Body.String())
	}
	if r = call("GET", "/api/admin/plugin-apps", nil, cookie, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"apps":[]`) {
		t.Fatalf("failed developer upload appeared in app list: %d %s", r.Code, r.Body.String())
	}
	if r = postPackage(pkg, `["storage"]`); r.Code != 400 {
		t.Fatalf("unapproved controller: %d %s", r.Code, r.Body.String())
	}
	if r = postPackage(pkg, `["storage","controller"]`); r.Code != 201 {
		t.Fatalf("install: %d %s", r.Code, r.Body.String())
	}
	if r = call("GET", "/api/admin/plugin-apps", nil, cookie, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "community.tictactoe") {
		t.Fatalf("list: %d %s", r.Code, r.Body.String())
	}
	r = call("GET", "/api/plugin-apps/assets/community.tictactoe/index.html", nil, nil, "")
	if r.Code != 200 {
		t.Fatalf("asset: %d %s", r.Code, r.Body.String())
	}
	if !strings.Contains(r.Body.String(), "runtime-bridge.js") {
		t.Fatal("bridge was not injected")
	}
	if !strings.Contains(r.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatal("asset sandbox missing")
	}
	if strings.Contains(r.Header().Get("Content-Security-Policy"), " 'unsafe-eval'") {
		t.Fatal("unsafe javascript eval permitted")
	}
	r = call("GET", "/plugin-apps/play?id=community.tictactoe", nil, cookie, "")
	if r.Code != 200 || !strings.Contains(r.Body.String(), "community.tictactoe") {
		t.Fatalf("runner: %d %s", r.Code, r.Body.String())
	}
	r = call("GET", "/plugin-apps/runner.js", nil, cookie, "")
	if r.Code != 200 {
		t.Fatalf("runner JS: %d", r.Code)
	}
	r = call("POST", "/api/admin/plugin-apps/community.tictactoe/bridge", []byte(`{"method":"storage.set","payload":{"key":"wins","value":3}}`), nil, "application/json")
	if r.Code != 401 {
		t.Fatalf("anonymous bridge permitted: %d", r.Code)
	}
	r = call("POST", "/api/admin/plugin-apps/community.tictactoe/bridge", []byte(`{"method":"storage.set","payload":{"key":"wins","value":3}}`), cookie, "application/json")
	if r.Code != 200 {
		t.Fatalf("storage.set: %d %s", r.Code, r.Body.String())
	}
	r = call("POST", "/api/admin/plugin-apps/community.tictactoe/bridge", []byte(`{"method":"storage.get","payload":{"key":"wins"}}`), cookie, "application/json")
	if r.Code != 200 {
		t.Fatalf("storage.get: %d %s", r.Code, r.Body.String())
	}
	var data struct {
		Value json.RawMessage `json:"value"`
	}
	if e := json.Unmarshal(r.Body.Bytes(), &data); e != nil || string(data.Value) != "3" {
		t.Fatalf("storage.get mismatch: %s error=%v", r.Body.String(), e)
	}
	r = call("POST", "/api/admin/plugin-apps/community.tictactoe/bridge", []byte(`{"method":"admin.shutdown","payload":{}}`), cookie, "application/json")
	if r.Code != 400 {
		t.Fatalf("unexpected bridge operation: %d", r.Code)
	}
	r = call("PUT", "/api/admin/plugin-apps/community.tictactoe/enabled", []byte(`{"enabled":false}`), cookie, "application/json")
	if r.Code != 200 {
		t.Fatalf("disable: %d %s", r.Code, r.Body.String())
	}
	r = call("GET", "/plugin-apps/play?id=community.tictactoe", nil, cookie, "")
	if r.Code != 403 {
		t.Fatalf("disabled game launched: %d", r.Code)
	}
	r = call("PUT", "/api/admin/plugin-apps/community.tictactoe/enabled", []byte(`{"enabled":true}`), cookie, "application/json")
	if r.Code != 200 {
		t.Fatalf("enable: %d %s", r.Code, r.Body.String())
	}
	// Replacing trusted app code via the real Admin install endpoint must revoke
	// permanent camera approval, even when the package keeps the same ID.
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.CameraApprovedApps = []string{"community.tictactoe"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if r = postPackage(cameraFixturePackage(t), `["camera","storage"]`); r.Code != 201 {
		t.Fatalf("camera app update: %d %s", r.Code, r.Body)
	}
	updated, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || len(updated.ParentalControl.CameraApprovedApps) != 0 {
		t.Fatalf("app update inherited camera grant: %#v %v", updated.ParentalControl.CameraApprovedApps, err)
	}
	r = call("DELETE", "/api/admin/plugin-apps/community.tictactoe", nil, cookie, "")
	if r.Code != 204 {
		t.Fatalf("remove: %d %s", r.Code, r.Body.String())
	}
	r = call("GET", "/api/plugin-apps/assets/community.tictactoe/index.html", nil, nil, "")
	if r.Code != 404 {
		t.Fatalf("still serves removed plugin: %d", r.Code)
	}
}
