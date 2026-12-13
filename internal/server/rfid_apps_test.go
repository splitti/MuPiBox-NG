package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestRFIDCommunityAppLaunch(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	app, err := manager.Install(examplePluginPayload(t), []string{"storage", "controller"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Services: store.ServiceSettings{CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	handler := a.Handler()
	if err = a.validateRFIDAssignmentTarget("community-app", "https://example.com"); err == nil {
		t.Fatal("URL accepted")
	}
	if err = a.validateRFIDAssignmentTarget("community-app", "community.missing"); err == nil {
		t.Fatal("unknown app accepted")
	}
	if err = a.validateRFIDAssignmentTarget("community-app", app.ID); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"CAFE01", "CAFE02"} {
		if _, err = db.CreateRFIDBinding("", uid, "community-app", app.ID); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(uid string) { a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now()}) }
	claim := func(addr, host, origin, contentType, fetchSite string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/plugin-apps/touch/rfid-launch", strings.NewReader("{}"))
		req.RemoteAddr, req.Host = addr, host
		req.Header.Set("Content-Type", contentType)
		if fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	local := func() *httptest.ResponseRecorder {
		return claim("127.0.0.1:12345", "127.0.0.1:8090", "", "application/json;charset=UTF-8", "")
	}
	scan("CAFE01")
	if !a.hasRFIDAppLaunch() {
		t.Fatal("scan not queued")
	}
	for _, r := range []*httptest.ResponseRecorder{claim("192.168.249.10:12345", "127.0.0.1:8090", "", "application/json;charset=UTF-8", ""), claim("127.0.0.1:12345", "evil.example", "", "application/json;charset=UTF-8", ""), claim("127.0.0.1:12345", "127.0.0.1:8090", "null", "application/json;charset=UTF-8", ""), claim("127.0.0.1:12345", "127.0.0.1:8090", "", "application/json;charset=UTF-8", "same-origin"), claim("127.0.0.1:12345", "127.0.0.1:8090", "", "text/plain", ""), claim("127.0.0.1:12345", "127.0.0.1:8090", "", "application/json;broken", "")} {
		if r.Code != 403 {
			t.Fatalf("untrusted claim %d: %s", r.Code, r.Body)
		}
	}
	if !a.hasRFIDAppLaunch() {
		t.Fatal("denied requests consumed the queued launch")
	}
	if r := local(); r.Code != 200 || !strings.Contains(r.Body.String(), app.ID) {
		t.Fatalf("claim: %d %s", r.Code, r.Body)
	}
	if r := local(); r.Code != 200 || strings.Contains(r.Body.String(), app.ID) {
		t.Fatalf("replayed claim: %d %s", r.Code, r.Body)
	}
	scan("CAFE01")
	if a.hasRFIDAppLaunch() {
		t.Fatal("duplicate scan queued")
	}
	scan("CAFE02")
	if !a.hasRFIDAppLaunch() {
		t.Fatal("second card not queued")
	}
	if err = manager.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	if r := local(); r.Code != 403 {
		t.Fatalf("disabled app allowed: %d %s", r.Code, r.Body)
	}
	if err = manager.SetEnabled(app.ID, true); err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.BlockedProviders = []string{"games"}
	if err = db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	scan("CAFE01")
	if a.hasRFIDAppLaunch() {
		t.Fatal("parental block bypassed")
	}
}
