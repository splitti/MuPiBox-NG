package server

import (
	"encoding/json"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCommunitySecurityTabAdminConsentAndPrivacy(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	config := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(config); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	manager := pluginAppManager()
	data := pluginAdminPagePackage(t)
	manifest, err := pluginapps.Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Install(data, manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	routes := api.Handler()
	send := func(method, path, body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		routes.ServeHTTP(out, req)
		return out
	}
	const endpoint = "/api/admin/plugin-apps/security"
	if got := send("GET", endpoint, "", "", nil); got.Code == 200 {
		t.Fatal("anonymous user can see app activity")
	}
	pw := send("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin123"}`, "", nil)
	if pw.Code != 200 {
		t.Fatalf("setup admin: %d %s", pw.Code, pw.Body.String())
	}
	login := send("POST", "/api/admin/login", `{"password":"secure-admin123"}`, "", nil)
	var cookie *http.Cookie
	for _, v := range login.Result().Cookies() {
		if v.Name == adminSessionCookie {
			cookie = v
			break
		}
	}
	if cookie == nil {
		t.Fatal("missing session")
	}
	communityAppActivity.record(manifest.ID, "audio.note")
	show := send("GET", endpoint, "", "", cookie)
	if show.Code != 200 {
		t.Fatalf("security overview: %d %s", show.Code, show.Body.String())
	}
	var overview struct {
		QtOptIn              bool `json:"qt_opt_in"`
		QtRuntimeInstallable bool `json:"qt_runtime_installable"`
		Apps                 []struct {
			ID       string              `json:"id"`
			Activity appSecurityActivity `json:"activity"`
			Grants   map[string]bool     `json:"grants"`
		} `json:"apps"`
	}
	if err = json.Unmarshal(show.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.QtOptIn || overview.QtRuntimeInstallable || len(overview.Apps) != 1 || overview.Apps[0].ID != manifest.ID || overview.Apps[0].Activity.Methods["audio.note"] < 1 {
		t.Fatalf("incorrect security snapshot: %s", show.Body.String())
	}
	if strings.Contains(show.Body.String(), "secure-admin123") {
		t.Fatal("admin password leaked in security overview")
	}
	const consent = "/api/admin/plugin-apps/qt-consent"
	if response := send("PUT", consent, `{"enabled":true}`, "", cookie); response.Code != 403 {
		t.Fatalf("missing same-origin check: %d", response.Code)
	}
	if response := send("PUT", consent, `{"enabled":true}`, "https://evil.invalid", cookie); response.Code != 403 {
		t.Fatalf("cross-site origin accepted: %d", response.Code)
	}
	if response := send("PUT", consent, `{"enabled":true,"foo":1}`, "http://example.com", cookie); response.Code == 200 {
		t.Fatal("unknown consent field accepted")
	}
	if response := send("PUT", consent, `{"enabled":true}`, "http://example.com", cookie); response.Code != 200 {
		t.Fatalf("owner consent not persisted: %d %s", response.Code, response.Body.String())
	}
	if !manager.QtRuntimeConsentGet() {
		t.Fatal("opt-in not saved")
	}
	if response := send("PUT", consent, `{"enabled":false}`, "http://example.com", cookie); response.Code != 200 {
		t.Fatalf("revoke failed: %d", response.Code)
	}
	if manager.QtRuntimeConsentGet() {
		t.Fatal("revocation not saved")
	}
	if response := send("PUT", "/api/admin/plugin-apps/"+manifest.ID+"/qt-runtime-approval", `{"approved":true}`, "http://example.com", cookie); response.Code == 200 {
		t.Fatal("web app was given native executable Qt permission")
	}
}
