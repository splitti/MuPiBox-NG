package server

import (
	"mupibox/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPluginTouchRenewOnlyExpiredWebSessions(t *testing.T) {
	s := touchTokenStore{tokens: map[string]pluginTouchSession{}}
	const id = "community.fixture"
	token, err := s.issue(id, true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err = s.renew(id, token, now); err == nil {
		t.Fatal("renewed before expiry")
	}
	entry := s.tokens[token]
	entry.expires = now.Add(-time.Minute)
	s.tokens[token] = entry
	if s.valid(id, token) || !s.canRenew(id, token, now) {
		t.Fatal("expired token valid or not renewable")
	}
	if _, err = s.renew("community.other", token, now); err == nil {
		t.Fatal("cross-app renewal")
	}
	next, err := s.renew(id, token, now)
	if err != nil || !s.valid(id, next) || s.valid(id, token) {
		t.Fatal("rotation failed", err)
	}
	if _, err = s.renew(id, token, now); err == nil {
		t.Fatal("old token reused")
	}
	s.revokeApp(id)
	if _, err = s.renew(id, next, now.Add(touchTokenTTL+time.Minute)); err == nil {
		t.Fatal("revoked session renewed")
	}
	native, err := s.new(id)
	if err != nil {
		t.Fatal(err)
	}
	entry = s.tokens[native]
	entry.expires = now.Add(-time.Minute)
	s.tokens[native] = entry
	if _, err = s.renew(id, native, now); err == nil {
		t.Fatal("native session renewed")
	}
	stale, err := s.issue(id, true)
	if err != nil {
		t.Fatal(err)
	}
	entry = s.tokens[stale]
	entry.expires = now.Add(-touchRenewGrace - time.Minute)
	s.tokens[stale] = entry
	if _, err = s.renew(id, stale, now); err == nil {
		t.Fatal("stale session renewed")
	}
}

func TestPluginTouchRenewRouteRejectsCrossOriginAndRevoked(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	const id = "community.renewfixture"
	if _, err := manager.Install(photoFixturePackage(t, id, []string{"storage"}), []string{"storage"}); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "en", AdminLanguage: "en", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	handler := a.Handler()
	token, err := pluginTouchTokens.issue(id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pluginTouchTokens.revokeApp(id)
	pluginTouchTokens.mu.Lock()
	entry := pluginTouchTokens.tokens[token]
	entry.expires = time.Now().Add(-time.Minute)
	pluginTouchTokens.tokens[token] = entry
	pluginTouchTokens.mu.Unlock()
	call := func(path, origin, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8090"+path, strings.NewReader(`{"method":"storage.set","payload":{"key":"day","value":1}}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MuPiBox-Touch-Session", token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	base := "/api/plugin-apps/touch/" + id
	w := call(base+"/bridge", "", "127.0.0.1:32000")
	if w.Code != 403 || w.Header().Get("X-MuPiBox-Touch-Renew") != "1" {
		t.Fatal("missing pre-dispatch renewal signal")
	}
	for _, origin := range []string{"", "null", "https://example.invalid"} {
		if w = call(base+"/renew", origin, "127.0.0.1:32000"); w.Code != 403 {
			t.Fatalf("untrusted origin accepted: %s", origin)
		}
	}
	if w = call(base+"/renew", "http://127.0.0.1:8090", "192.0.2.9:32000"); w.Code != 403 {
		t.Fatal("remote renewal accepted")
	}
	if w = call(base+"/renew", "http://127.0.0.1:8090", "127.0.0.1:32000"); w.Code != 200 {
		t.Fatal("valid renewal rejected", w.Body.String())
	}
	if w = call(base+"/bridge", "", "127.0.0.1:32000"); w.Code != 403 || w.Header().Get("X-MuPiBox-Touch-Renew") != "" {
		t.Fatal("consumed token renewable")
	}
}
