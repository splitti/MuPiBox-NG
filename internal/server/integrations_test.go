package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
	"mupibox/internal/wled"
)

func integrationManifest(id, permission string) pluginapps.Manifest {
	return pluginapps.Manifest{APIVersion: "1", ID: id, Name: id, Version: "1.0.0", Runtime: "web", Entry: "index.html", Permissions: []string{permission}}
}

func setCommunityApps(t *testing.T, a *API, on bool) {
	t.Helper()
	if _, err := a.Store.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: on}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
}

// useIntegration installs an enabled app for each permission, as a box has it
// where the integration runs.
func useIntegration(t *testing.T, a *API, permissions ...string) *pluginapps.Manager {
	t.Helper()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	for _, permission := range permissions {
		if _, err := manager.Install(manifestPackage(t, integrationManifest("community."+permission, permission)), []string{permission}); err != nil {
			t.Fatal(err)
		}
	}
	setCommunityApps(t, a, true)
	return manager
}

func TestIntegrationNeedsSwitchAppAndPermission(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	manager := useIntegration(t, a, "wled")
	want := func(what string, active bool) {
		t.Helper()
		if a.integrationActive("wled") != active {
			t.Fatal(what, "active should be", active)
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want("everything on", true)
	if a.integrationActive("audiobookshelf") {
		t.Fatal("another integration became active")
	}
	setCommunityApps(t, a, false)
	want("apps switched off", false)
	setCommunityApps(t, a, true)
	check(manager.SetEnabled("community.wled", false))
	want("app disabled", false)
	check(manager.SetEnabled("community.wled", true))
	_, err := manager.AppPermissionGrantsSet("community.wled", "wled", false)
	check(err)
	want("permission revoked", false)
	if installed, active := manager.PermissionUse("wled"); len(installed) != 1 || len(active) != 0 {
		t.Fatal("the settings must stay reachable", installed, active)
	}
	// A second app keeps the integration going, and the last one ends it.
	_, err = manager.Install(manifestPackage(t, integrationManifest("community.other", "wled")), []string{"wled"})
	check(err)
	want("second app", true)
	check(manager.Remove("community.wled"))
	want("first app removed", true)
	check(manager.Remove("community.other"))
	want("no app left", false)
}

func TestWLEDFollowsTheApp(t *testing.T) {
	address, sent := fakeWLED(t, 0)
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: address,
		Events: map[string]wled.Action{wled.EventStart: {Type: "on"}, wled.EventShutdown: {Type: "off"}}}}})
	manager := useIntegration(t, a, "wled")
	if err := manager.SetEnabled("community.wled", false); err != nil {
		t.Fatal(err)
	}
	running := func() bool { a.wled.mu.Lock(); defer a.wled.mu.Unlock(); return a.wled.cancel != nil }
	a.StartWLED(context.Background())
	a.wledPoweroff()
	if running() || len(sent()) != 0 {
		t.Fatal("lights used without an active app", sent())
	}
	if err := manager.SetEnabled("community.wled", true); err != nil {
		t.Fatal(err)
	}
	a.integrationsChanged()
	if !running() {
		t.Fatal("events do not follow the enabled app")
	}
	// An unrelated app must not restart the watching.
	stopped := make(chan struct{})
	a.wled.mu.Lock()
	old := a.wled.cancel
	a.wled.cancel = func() { close(stopped); old() }
	a.wled.mu.Unlock()
	if _, err := a.installPluginApp(manager, "community.game", func() (pluginapps.App, error) {
		return manager.Install(manifestPackage(t, integrationManifest("community.game", "storage")), []string{"storage"})
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
		t.Fatal("an unrelated installation restarted the watching")
	default:
	}
	if err := manager.Remove("community.wled"); err != nil {
		t.Fatal(err)
	}
	a.integrationsChanged()
	select {
	case <-stopped:
	default:
		t.Fatal("still watching without an app")
	}
	a.Shutdown()
}

// An integration switched off while a book plays: it stops, cannot be started
// from the queue, and the position reaches the server once it is back.
func TestAudiobookStopsWithItsApp(t *testing.T) {
	a, fake, backend := absTestAPI(t, true)
	manager := pluginAppManager()
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal(err)
	}
	backend.play(20)
	waitFor(t, "position", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current >= 20 })
	if err := manager.SetEnabled("community.audiobookshelf", false); err != nil {
		t.Fatal(err)
	}
	uploads := len(fake.uploads())
	a.integrationsChanged()
	if state := a.Player.Status().State; state != "stopped" {
		t.Fatal("still", state)
	}
	// The watcher of the book notices the stop on its own time. End it here, so
	// that it cannot send its own last position after the app is back on.
	a.abs.mu.Lock()
	a.abs.cancel()
	a.abs.mu.Unlock()
	if a.audiobookshelfCatalogReady() {
		t.Fatal("search still offered")
	}
	if err := a.absPlay(context.Background(), "b1", false); !errors.Is(err, errIntegrationInactive) {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerAudiobookshelf(mux)
	get := func(path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:1"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	stream := "/api/audiobookshelf/stream/" + a.absStreamKey() + "/b1/2"
	if code := get(stream); code != 403 {
		t.Fatal("stream", code)
	}
	if code := get("/api/audiobookshelf/cover/b1"); code != 404 {
		t.Fatal("cover", code)
	}
	// Listened to, but not delivered while the app was off.
	position := absPosition(t, a, "")
	position.At, position.Pending = position.At+1, true
	a.absSavePosition("", "b1", position)
	a.absPush(context.Background(), "", "b1", position)
	a.absFlush(context.Background(), "")
	if got := len(fake.uploads()); got != uploads || !absPosition(t, a, "").Pending {
		t.Fatal("position sent or forgotten", got, uploads)
	}
	if err := manager.SetEnabled("community.audiobookshelf", true); err != nil {
		t.Fatal(err)
	}
	a.integrationsChanged()
	a.absFlush(context.Background(), "")
	if len(fake.uploads()) != uploads+1 || absPosition(t, a, "").Pending {
		t.Fatal("position not delivered later")
	}
	if code := get(stream); code != 206 {
		t.Fatal("stream after enabling", code)
	}
}

func TestOtherPlaybackSurvivesIntegrationChanges(t *testing.T) {
	a, _, _ := absTestAPI(t, false)
	if err := a.Player.Execute(core.Command{Action: "radio", StreamURL: "http://radio.example/x", Title: "R", TrackID: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := pluginAppManager().Remove("community.audiobookshelf"); err != nil {
		t.Fatal(err)
	}
	a.integrationsChanged()
	if state := a.Player.Status().State; state == "stopped" {
		t.Fatal("the radio was stopped")
	}
}

func TestIntegrationAppsStartDisabledUntilSetUp(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), Version: "1.2.0-test.10"}
	manager := useIntegration(t, a)
	m := integrationManifest("community.lamp", "wled")
	m.Integrations = []pluginapps.Integration{{Point: "smart-home", Use: "wled"}}
	install := func() pluginapps.App {
		t.Helper()
		app, err := a.installPluginApp(manager, m.ID, func() (pluginapps.App, error) {
			return manager.Install(manifestPackage(t, m), m.Permissions, a.pluginInstallOptions())
		})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	if install().Enabled {
		t.Fatal("runs before it is set up")
	}
	// Parents may enable it before; an update keeps their choice.
	if err := manager.SetEnabled(m.ID, true); err != nil {
		t.Fatal(err)
	}
	m.Version = "1.1.0"
	if !install().Enabled {
		t.Fatal("the update switched the app off")
	}
	if err := manager.Remove(m.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveWLED(store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: "192.168.1.9:80"}}}); err != nil {
		t.Fatal(err)
	}
	if !install().Enabled {
		t.Fatal("already set up, but disabled")
	}
}

// A package for a later release names permissions and integrations this one
// does not know. Parents learn which release it needs, and nothing changes.
func TestPackageForALaterRelease(t *testing.T) {
	a := wledTestAPI(t, store.WLEDConfig{})
	a.Version = "1.2.0-test.10"
	manager := useIntegration(t, a, "camera")
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.CameraApprovedApps = []string{"community.camera"}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	handler := a.Handler()
	cookie := adminSessionForTest(t, handler)
	m := integrationManifest("community.camera", "holograms")
	m.Version, m.Requires, m.Integrations = "2.0.0", &pluginapps.Requires{NG: "9.0.0"}, []pluginapps.Integration{{Point: "ceiling", Use: "holograms"}}
	blob := manifestPackage(t, m)
	var form bytes.Buffer
	parts := multipart.NewWriter(&form)
	file, err := parts.CreateFormFile("package", "x.mupiapp")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write(blob)
	_ = parts.WriteField("approved_permissions", `["holograms"]`)
	_ = parts.Close()
	for path, body := range map[string]struct {
		kind string
		data []byte
	}{"inspect": {"application/octet-stream", blob}, "install": {parts.FormDataContentType(), form.Bytes()}} {
		r := httptest.NewRequest("POST", "/api/admin/plugin-apps/"+path, bytes.NewReader(body.data))
		r.Header.Set("Content-Type", body.kind)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 409 || !strings.Contains(w.Body.String(), `"min_ng":"9.0.0"`) || !strings.Contains(w.Body.String(), `"incompatible"`) {
			t.Error(path, w.Code, w.Body.String())
		}
	}
	settings, _, err = a.Store.LoadBoxSettings()
	if err != nil || !slices.Equal(settings.ParentalControl.CameraApprovedApps, []string{"community.camera"}) {
		t.Error("camera approval withdrawn", settings.ParentalControl.CameraApprovedApps, err)
	}
	if app, err := manager.Lookup("community.camera"); err != nil || app.Version != "1.0.0" {
		t.Error("the installed version was touched", app.Version, err)
	}
	// The same package on a box that is new enough gets the full check.
	if err := pluginapps.CheckHost(blob, "9.0.0-test.1"); err != nil {
		t.Error(err)
	}
	if _, err := pluginapps.Inspect(blob); err == nil {
		t.Error("unknown permission accepted")
	}
}

// The handlers for apps, permissions and settings all lead to the same check.
func TestIntegrationRoutes(t *testing.T) {
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: "192.168.1.9:80",
		Events: map[string]wled.Action{wled.EventShutdown: {Type: "off"}}}}})
	useIntegration(t, a, "wled")
	a.StartWLED(context.Background())
	t.Cleanup(a.Shutdown)
	handler := a.Handler()
	cookie := adminSessionForTest(t, handler)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://box.test"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://box.test")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatal(method, path, w.Code, w.Body.String())
		}
		return w
	}
	running := func(what string, want bool) {
		t.Helper()
		a.wled.mu.Lock()
		got := a.wled.cancel != nil
		a.wled.mu.Unlock()
		var answer struct {
			Integrations map[string]integrationStatus `json:"integrations"`
		}
		if err := json.Unmarshal(call("GET", "/api/admin/integrations", "").Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		if got != want || answer.Integrations["wled"].Active != want {
			t.Fatal(what, "watching:", got, answer.Integrations["wled"])
		}
	}
	running("start", true)
	app := "/api/admin/plugin-apps/community.wled"
	call("PUT", app+"/enabled", `{"enabled":false}`)
	running("disabled", false)
	var status struct {
		Integrations map[string]integrationStatus `json:"integrations"`
	}
	_ = json.Unmarshal(call("GET", "/api/admin/integrations", "").Body.Bytes(), &status)
	if s := status.Integrations["wled"]; !s.Installed || !s.Configured || !slices.Equal(s.Apps, []string{"community.wled"}) {
		t.Fatalf("%+v", s)
	}
	if s := status.Integrations["links"]; s.Installed || s.Configured || s.Apps == nil || len(status.Integrations) != len(pluginapps.IntegrationNames()) {
		t.Fatalf("%+v", status)
	}
	call("PUT", app+"/enabled", `{"enabled":true}`)
	running("enabled", true)
	call("PUT", app+"/permissions", `{"permission":"wled","enabled":false}`)
	running("permission revoked", false)
	call("PUT", app+"/permissions", `{"permission":"wled","enabled":true}`)
	running("permission granted", true)
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true} {
		settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: on}
		body, _ := json.Marshal(settings)
		call("PUT", "/api/admin/settings", string(body))
		running("switch for all apps", on)
	}
	call("DELETE", app, "")
	running("removed", false)
	// The settings outlive the app.
	if cfg, err := a.Store.LoadWLED(); err != nil || len(cfg.Devices) != 1 {
		t.Fatal(cfg, err)
	}
}

// Settings are removed on request only, and never while an app still uses them.
func TestForgetIntegrationSettings(t *testing.T) {
	a := wledTestAPI(t, store.WLEDConfig{})
	manager := useIntegration(t, a, "audiobookshelf", "homeassistant")
	save := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	save(a.Store.SaveAudiobookshelf(store.AudiobookshelfConfig{ServerURL: "https://abs.example.com", Libraries: []string{"lib"}}))
	save(a.Store.SaveAudiobookshelfToken("synthetic-token"))
	save(a.Store.SaveAudiobookPosition("", "book", store.AudiobookPosition{Title: "Book", Current: 5, Duration: 10}))
	save(a.Store.SaveWLED(store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "one", Name: "Light", Address: "192.168.1.50"}}}))
	save(saveChildHAConfig(childHAConfig{URL: "http://192.168.1.10:8123", Token: "synthetic", Entities: []childHAEntity{}}))

	t.Cleanup(a.Shutdown)
	// Through the whole server: the login is checked for every admin path.
	handler := a.Handler()
	remove := func(cookie *http.Cookie, name string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodDelete, "http://box.test/api/admin/integrations/"+name, nil)
		r.Header.Set("Origin", "http://box.test")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if code := remove(nil, "audiobookshelf"); code == http.StatusOK {
		t.Fatal("removed without a password")
	}
	cookie := adminSessionForTest(t, handler)
	// A token without entities does not work yet, but it is kept and said so.
	if a.integrationConfigured("homeassistant") || !a.integrationStored("homeassistant") {
		t.Fatal("a saved token must count as stored")
	}
	if a.integrationStored("links") {
		t.Fatal("nothing saved for links")
	}
	save(saveCommunityLinks(communityLinksConfig{AllowedURLs: []string{"https://example.org/"}}))
	if a.integrationConfigured("links") || !a.integrationStored("links") {
		t.Fatal("saved addresses must count as stored")
	}
	if code := remove(nil, "audiobookshelf"); code != http.StatusUnauthorized {
		t.Fatal("removed without a login:", code)
	}
	if code := remove(cookie, "nothing"); code != http.StatusNotFound {
		t.Fatal("unknown:", code)
	}
	save(manager.SetEnabled("community.audiobookshelf", false))
	if code := remove(cookie, "audiobookshelf"); code != http.StatusConflict {
		t.Fatal("removed while a disabled app is installed:", code)
	}
	save(manager.Remove("community.audiobookshelf"))
	if code := remove(cookie, "audiobookshelf"); code != http.StatusOK {
		t.Fatal("remove:", code)
	}
	token, err := a.Store.LoadAudiobookshelfToken()
	save(err)
	cfg, err := a.Store.LoadAudiobookshelf()
	save(err)
	positions, err := a.Store.AudiobookPositions("")
	save(err)
	if token != "" || cfg.ServerURL != "" || len(cfg.Libraries) != 0 || len(positions) != 1 {
		t.Fatal(token != "", cfg, positions)
	}
	wled, err := a.Store.LoadWLED()
	save(err)
	if ha, err := loadChildHAConfig(); err != nil || ha.Token == "" || len(wled.Devices) != 1 {
		t.Fatal("another integration lost its settings", err)
	}
	if code := remove(cookie, "wled"); code != http.StatusOK {
		t.Fatal("remove wled:", code)
	}
	if wled, err = a.Store.LoadWLED(); err != nil || len(wled.Devices) != 0 {
		t.Fatal(wled, err)
	}
	if code := remove(cookie, "homeassistant"); code != http.StatusConflict {
		t.Fatal("homeassistant app is still installed:", code)
	}
	save(manager.Remove("community.homeassistant"))
	if code := remove(cookie, "homeassistant"); code != http.StatusOK {
		t.Fatal("remove homeassistant:", code)
	}
	if ha, err := loadChildHAConfig(); err != nil || ha.Token != "" || ha.URL != "" {
		t.Fatal("still there", err)
	}
}
