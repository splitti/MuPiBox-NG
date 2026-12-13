package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func TestCommunityAdminSettingsRequireRealAdminSessionAndSameOrigin(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{
		CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true},
	}})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	manager := pluginAppManager()
	manifest, err := pluginapps.Inspect(examplePluginPayload(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Install(examplePluginPayload(t), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	get := func(method, url, body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		if method == http.MethodPut || method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	base := "/api/admin/plugin-apps/" + manifest.ID + "/admin-settings"
	if r := get("GET", base, "", "", nil); r.Code == 200 {
		t.Fatal("Admin data accessible without Admin password")
	}
	pw := get("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin123"}`, "", nil)
	if pw.Code != 200 {
		t.Fatalf("setup password: %d %s", pw.Code, pw.Body.String())
	}
	if r := get("GET", base, "", "", nil); r.Code != 401 {
		t.Fatalf("missing session: %d", r.Code)
	}
	login := get("POST", "/api/admin/login", `{"password":"secure-admin123"}`, "", nil)
	var cookie *http.Cookie
	for _, v := range login.Result().Cookies() {
		if v.Name == adminSessionCookie {
			cookie = v
			break
		}
	}
	if cookie == nil {
		t.Fatalf("no login cookie: %d %s", login.Code, login.Body.String())
	}
	response := get("GET", base, "", "", cookie)
	if response.Code != 200 {
		t.Fatalf("Admin get: %d %s", response.Code, response.Body.String())
	}
	var payload struct {
		Value    json.RawMessage `json:"value"`
		Revision string          `json:"revision"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	body := `{"value":{"lang":"de"},"expectedRevision":"` + payload.Revision + `"}`
	for name, origin := range map[string]string{"missing-origin": "", "evil-origin": "https://evil.invalid", "mismatched-protocol": "https://example.com"} {
		t.Run(name, func(t *testing.T) {
			r := get("PUT", base, body, origin, cookie)
			if r.Code != 403 {
				t.Fatalf("accepted %s: %d %s", name, r.Code, r.Body.String())
			}
		})
	}
	update := get("PUT", base, body, "http://example.com", cookie)
	if update.Code != 200 {
		t.Fatalf("valid update rejected: %d %s", update.Code, update.Body.String())
	}
	// The sandboxed game can read only the app-scoped, nonsecret config.
	// It cannot call the Admin write endpoint or choose a different app id.
	bridge := get("POST", "/api/admin/plugin-apps/"+manifest.ID+"/bridge",
		`{"method":"config.get","payload":{}}`, "http://example.com", cookie)
	if bridge.Code != 200 || !strings.Contains(bridge.Body.String(), `"lang":"de"`) {
		t.Fatalf("read-only scoped config.get failed: %d %s", bridge.Code, bridge.Body.String())
	}
	if bad := get("PUT", base, body, "http://example.com", cookie); bad.Code != 409 {
		t.Fatalf("stale write accepted: %d %s", bad.Code, bad.Body.String())
	}
	if cross := get("GET", "/api/admin/plugin-apps/community.other/admin-settings", "", "", cookie); cross.Code == 200 {
		t.Fatal("missing app accessible")
	}
}
