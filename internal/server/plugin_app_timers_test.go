package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPluginTimersBoundedOneShotAndProfileIsolation(t *testing.T) {
	var s pluginTimerState
	now := time.Now()
	first := pluginTimerKey{AppID: "community.clock", Profile: "one", Slot: 1}
	second := pluginTimerKey{AppID: "community.clock", Profile: "one", Slot: 2}
	other := pluginTimerKey{AppID: "community.clock", Profile: "two", Slot: 1}
	for _, key := range []pluginTimerKey{first, second, other} {
		if err := s.set(key, "1.0.0", 10*time.Second, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.set(pluginTimerKey{AppID: first.AppID, Profile: first.Profile, Slot: 3}, "1.0.0", time.Minute, now); err == nil {
		t.Fatal("third slot accepted")
	}
	if err := s.set(first, "1.0.0", time.Second, now); err == nil {
		t.Fatal("too-short delay accepted")
	}
	if s.hasDue("one", now) || s.anyDue(now) {
		t.Fatal("early launch")
	}
	if got := s.list(first.AppID, "one", "1.0.0"); len(got) != 2 {
		t.Fatalf("profile timers not isolated: %+v", got)
	}
	if got := s.list(first.AppID, "one", "2.0.0"); len(got) != 0 {
		t.Fatal("old version timers visible")
	}
	due := now.Add(10 * time.Second)
	if key, _, ok := s.claim("two", due); !ok || key != other {
		t.Fatal("wrong profile launch")
	}
	for _, want := range []pluginTimerKey{first, second} {
		if key, timer, ok := s.claim("one", due); !ok || key != want || !timer.Delivered {
			t.Fatalf("claim=%+v %+v %v", key, timer, ok)
		}
	}
	if _, _, ok := s.claim("one", due); ok {
		t.Fatal("repeated launch")
	}
	if err := s.set(first, "1.0.0", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if s.hasDue("one", now.Add(7*time.Minute)) {
		t.Fatal("stale alarm launched")
	}
	s.clearProfile("one")
	if len(s.list(first.AppID, "one", "1.0.0")) != 0 || len(s.list(first.AppID, "two", "1.0.0")) != 1 {
		t.Fatal("profile cleanup affected another profile")
	}
	s.clearApp(first.AppID)
	if len(s.list(first.AppID, "two", "1.0.0")) != 0 {
		t.Fatal("app cleanup failed")
	}
	for i := 0; i < pluginTimerLimit; i++ {
		key := pluginTimerKey{AppID: fmt.Sprintf("community.fixture%d", i), Slot: 1}
		if err := s.set(key, "1.0.0", time.Minute, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.set(first, "1.0.0", time.Minute, now); err == nil {
		t.Fatal("global limit exceeded")
	}
}

func TestPluginTimerRoutesRequireLocalGrantAndRecheckAtDelivery(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	const id = "community.timerfixture"
	const other = "community.no-timer"
	for _, spec := range []struct {
		id     string
		grants []string
	}{{id, []string{"timers"}}, {other, []string{"storage"}}} {
		if _, err := manager.Install(photoFixturePackage(t, spec.id, spec.grants), spec.grants); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "en", AdminLanguage: "en", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	token, err := pluginTouchTokens.new(id)
	if err != nil {
		t.Fatal(err)
	}
	defer pluginTouchTokens.revoke(token)
	otherToken, err := pluginTouchTokens.new(other)
	if err != nil {
		t.Fatal(err)
	}
	defer pluginTouchTokens.revoke(otherToken)
	call := func(method, path, body, session, remote, origin string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", session)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	local := "127.0.0.1:3212"
	remote := "192.0.2.9:3212"
	route := "/api/plugin-apps/touch/" + id + "/bridge"
	body := `{"method":"timer.set","payload":{"slot":1,"delaySeconds":60}}`
	call("POST", route, body, "", local, "", 403)
	call("POST", route, body, otherToken, local, "", 403)
	call("POST", route, body, token, remote, "", 403)
	call("POST", "/api/plugin-apps/touch/"+other+"/bridge", body, otherToken, local, "", 403)
	call("POST", route, `{"method":"timer.set","payload":{"slot":3,"delaySeconds":60}}`, token, local, "", 400)
	call("POST", route, body, token, local, "", 200)
	app, err := manager.Lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	key := pluginTimerKey{AppID: id, Slot: 1}
	if err = api.pluginTimers.set(key, app.Version, 10*time.Second, time.Now().Add(-11*time.Second)); err != nil {
		t.Fatal(err)
	}
	ui := call("GET", "/api/ui-state", "", "", local, "", 200)
	if !strings.Contains(ui.Body.String(), `"community_timer_pending":true`) {
		t.Fatal("native host did not see due timer")
	}
	ui = call("GET", "/api/ui-state", "", "", remote, "", 200)
	if strings.Contains(ui.Body.String(), "community_timer_pending") {
		t.Fatal("timer leaked to network client")
	}
	claim := "/api/plugin-apps/touch/timer-launch"
	call("POST", claim, "{}", "", remote, "", 403)
	call("POST", claim, "{}", "", local, "http://127.0.0.1:8090", 403)
	w := call("POST", claim, "{}", "", local, "", 200)
	var result struct {
		Slot int
		App  struct{ ID string }
	}
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Slot != 1 || result.App.ID != id {
		t.Fatalf("unexpected claim: %s", w.Body.String())
	}
	w = call("POST", claim, "{}", "", local, "", 200)
	if strings.Contains(w.Body.String(), id) {
		t.Fatal("duplicate launch")
	}
	if err = api.pluginTimers.set(key, app.Version, 10*time.Second, time.Now().Add(-11*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = manager.AppPermissionGrantsSet(id, "timers", false); err != nil {
		t.Fatal(err)
	}
	w = call("POST", claim, "{}", "", local, "", 200)
	if strings.Contains(w.Body.String(), id) {
		t.Fatal("revoked timer launched")
	}
	call("POST", route, body, token, local, "", 403)
}

func TestPluginTimersPersistAcrossCoreRestartAndClaim(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var s, restored, again pluginTimerState
	if err = s.initialize(db); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	key := pluginTimerKey{AppID: "community.fixture", Profile: "child", Slot: 1}
	if err = s.set(key, "1.0.0", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if err = restored.initialize(db); err != nil {
		t.Fatal(err)
	}
	if !restored.hasDue("child", now.Add(time.Minute)) {
		t.Fatal("timer lost")
	}
	if _, _, ok := restored.claim("child", now.Add(time.Minute)); !ok {
		t.Fatal("claim failed")
	}
	if err = again.initialize(db); err != nil {
		t.Fatal(err)
	}
	if again.hasDue("child", now.Add(time.Minute)) {
		t.Fatal("claim replayed after restart")
	}
	if err = again.clearProfile("child"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.LoadCommunityTimers()
	if err != nil || len(rows) != 0 {
		t.Fatal("profile deletion did not persist", err)
	}
}
