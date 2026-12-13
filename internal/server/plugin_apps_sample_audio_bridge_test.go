package server

import (
	"mupibox/internal/store"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestPluginAudioBridgePermissionsAndStop(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", base)
	manager := pluginAppManager()
	for _, tc := range []struct {
		id    string
		perms []string
	}{
		{"community.sound-ok", []string{"audio"}}, {"community.sound-denied", []string{"storage"}},
	} {
		if _, err := manager.Install(photoFixturePackage(t, tc.id, tc.perms), tc.perms); err != nil {
			t.Fatal(err)
		}
	}
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	settings, found, err := db.LoadBoxSettings()
	if err != nil || !found {
		t.Fatalf("settings %v %v", found, err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	settings.Services.Games.AllowedGames = []string{"memory"}
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	call := func(id, method, body, token string, remote bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/plugin-apps/touch/"+id+"/bridge", strings.NewReader(`{"method":"`+method+`","payload":`+body+"}"))
		req.Host = "127.0.0.1:8090"
		req.RemoteAddr = "127.0.0.1:54444"
		if remote {
			req.RemoteAddr = "192.168.249.12:54444"
		}
		if token != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	token := func(id string) string {
		req := httptest.NewRequest("GET", "/plugin-apps/touch?id="+id, nil)
		req.RemoteAddr = "127.0.0.1:54444"
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("runner status %d: %s", rec.Code, rec.Body.String())
		}
		matches := regexp.MustCompile(`data-token="([a-f0-9]{64})"`).FindStringSubmatch(rec.Body.String())
		if len(matches) != 2 {
			t.Fatalf("token not found in runner")
		}
		return matches[1]
	}
	good := token("community.sound-ok")
	denied := token("community.sound-denied")
	if rec := call("community.sound-ok", "audio.sample.play", `{"asset":"assets/audio/hit.ogg","volume":50}`, "", false); rec.Code != 403 {
		t.Fatalf("missing token: %d", rec.Code)
	}
	if rec := call("community.sound-ok", "audio.sample.play", `{"asset":"assets/audio/hit.ogg","volume":50}`, good, true); rec.Code != 403 {
		t.Fatalf("remote request: %d", rec.Code)
	}
	if rec := call("community.sound-denied", "audio.music.play", `{"asset":"assets/audio/bg-music.ogg","volume":50}`, denied, false); rec.Code != 403 {
		t.Fatalf("missing audio permission: %d", rec.Code)
	}
	for _, method := range []string{"audio.music.play", "audio.music.prepare", "audio.sample.play", "audio.sample.prepare"} {
		if rec := call("community.sound-denied", method, `{"asset":"assets/audio/hit.ogg"}`, denied, false); rec.Code != 403 {
			t.Fatalf("missing permission %s: %d", method, rec.Code)
		}
		if rec := call("community.sound-ok", method, `{"asset":"assets/audio/hit.ogg"}`, "", false); rec.Code != 403 {
			t.Fatalf("missing session %s: %d", method, rec.Code)
		}
		for _, asset := range []string{"../secrets.ogg", "assets/../../etc/shadow", "assets/script.js"} {
			body := `{"asset":"` + asset + `","volume":50}`
			if rec := call("community.sound-ok", method, body, good, false); rec.Code == 200 {
				t.Fatalf("invalid asset accepted: %s", asset)
			}
		}
		if rec := call("community.sound-ok", method, `{"asset":"assets/audio/hit.ogg","volume":101}`, good, false); rec.Code == 200 {
			t.Fatalf("oversized volume accepted")
		}
	}
	// Gain requests must not require an asset or a decoder. They are gated by
	// the same session, permission and box volume policy as sound playback.
	for _, method := range []string{"audio.music.volume", "audio.sample.volume"} {
		body := `{"volume":65,"relative":true}`
		if rec := call("community.sound-ok", method, body, good, false); rec.Code != 200 {
			t.Fatalf("authorized volume %s: %d %s", method, rec.Code, rec.Body.String())
		}
		if rec := call("community.sound-ok", method, body, "", false); rec.Code != 403 {
			t.Fatalf("missing token for volume %s: %d", method, rec.Code)
		}
		if rec := call("community.sound-ok", method, body, good, true); rec.Code != 403 {
			t.Fatalf("remote volume request %s: %d", method, rec.Code)
		}
		if rec := call("community.sound-denied", method, body, denied, false); rec.Code != 403 {
			t.Fatalf("unapproved volume %s: %d", method, rec.Code)
		}
		for _, bad := range []string{`{"volume":101}`, `{"volume":-1}`} {
			if rec := call("community.sound-ok", method, bad, good, false); rec.Code == 200 {
				t.Fatalf("invalid volume allowed by %s", method)
			}
		}
	}
	for _, method := range []string{"audio.music.stop", "audio.sample.stop"} {
		if rec := call("community.sound-ok", method, `{}`, good, false); rec.Code != 200 {
			t.Fatalf("stop failed: %d %s", rec.Code, rec.Body.String())
		}
	}
}
