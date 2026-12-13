package server

import (
	"mupibox/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCommunityAppsIndependentSwitch(t *testing.T) {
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
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90},
		Services: store.ServiceSettings{CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Host = "127.0.0.1:8090"
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	if api.gamesEnabled() {
		t.Fatal("native games unexpectedly enabled")
	}
	if r := get("/api/plugin-apps/touch/apps"); r.Code != 200 || !strings.Contains(r.Body.String(), app.ID) {
		t.Fatalf("independent apps list %d %s", r.Code, r.Body)
	}
	if r := get("/plugin-apps/touch?id=" + app.ID); r.Code != 200 {
		t.Fatalf("independent launch %d %s", r.Code, r.Body)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.BlockedProviders = []string{"games"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if r := get("/api/plugin-apps/touch/apps"); r.Code != 403 {
		t.Fatalf("parental block bypassed: %d", r.Code)
	}
	settings.ParentalControl.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	if r := get("/api/plugin-apps/touch/apps"); strings.Contains(r.Body.String(), app.ID) {
		t.Fatal("disabled app exposed")
	}
	settings.Services.Games.Enabled = true
	settings.Services.CommunityApps.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if !api.gamesEnabled() {
		t.Fatal("native games unexpectedly disabled")
	}
	if r := get("/api/plugin-apps/touch/apps"); r.Code != 403 {
		t.Fatalf("disabled service exposed list %d", r.Code)
	}
	if r := get("/plugin-apps/touch?id=" + app.ID); r.Code != 403 {
		t.Fatalf("disabled service exposed runner %d", r.Code)
	}
}
