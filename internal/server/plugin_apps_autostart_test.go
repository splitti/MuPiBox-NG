package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestPluginAutostartRoutes(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	m := pluginAppManager()
	app, err := m.Install(examplePluginPayload(t), []string{"storage", "controller"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	h := a.Handler()
	const admin = "/api/admin/plugin-apps/autostart"
	const local = "/api/plugin-apps/touch/autostart"
	call := func(method, path, body, remote, host, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.RemoteAddr = remote
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	put := func(body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		return call("PUT", admin, body, "192.168.1.20:1234", "box.local", origin, cookie)
	}
	payload := "{\"app_id\":\"" + app.ID + "\"}"
	if w := put(payload, "http://box.local", nil); w.Code != 409 {
		t.Fatalf("unprotected: %d", w.Code)
	}
	cookie := adminSessionForTest(t, h)
	if w := put(payload, "http://evil.local", cookie); w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
	if w := put(payload, "", cookie); w.Code != 403 {
		t.Fatalf("missing origin: %d", w.Code)
	}
	if w := put("{\"app_id\":\"community.missing\"}", "http://box.local", cookie); w.Code != 400 {
		t.Fatalf("missing app: %d", w.Code)
	}
	if w := put(payload, "http://box.local", cookie); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if w := call("GET", local, "", "192.168.1.20:1234", "127.0.0.1:8090", "", nil); w.Code != 403 {
		t.Fatalf("LAN read: %d", w.Code)
	}
	if w := call("GET", local, "", "127.0.0.1:1234", "evil.local", "", nil); w.Code != 403 {
		t.Fatalf("foreign host: %d", w.Code)
	}
	w := call("GET", local, "", "127.0.0.1:1234", "127.0.0.1:8090", "", nil)
	if w.Code != 200 {
		t.Fatalf("local read: %d %s", w.Code, w.Body.String())
	}
	if pluginWebEngineAvailable() && !strings.Contains(w.Body.String(), app.ID) {
		t.Fatalf("app missing: %s", w.Body.String())
	}
	if !pluginWebEngineAvailable() && !strings.Contains(w.Body.String(), "\"app\":null") {
		t.Fatalf("unsupported renderer: %s", w.Body.String())
	}
	if err = m.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	w = call("GET", local, "", "127.0.0.1:1234", "127.0.0.1:8090", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "\"app\":null") {
		t.Fatalf("disabled: %d %s", w.Code, w.Body.String())
	}
}
