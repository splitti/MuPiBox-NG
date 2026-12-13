package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/store"
)

func TestCommunityClipCooldownAllowsSingleTTSTail(t *testing.T) {
	gate := &pluginSpeechGate{slots: make(map[string]*pluginSpeechSlot), pending: make(map[string]*ttsPlaybackInterruption)}
	const owner = "touch:single-completed-joke"
	tts, ok := gate.begin(owner, context.Background())
	if !ok {
		t.Fatal("TTS slot not granted")
	}
	if _, ok := gate.beginClip(owner, context.Background()); ok {
		t.Fatal("clip started while TTS busy")
	}
	gate.finish(owner, tts, "completed")
	clip, ok := gate.beginClip(owner, context.Background())
	if !ok {
		t.Fatal("one completed TTS must allow immediate laugh")
	}
	gate.finish(owner, clip, "completed")
	if _, ok := gate.beginClip(owner, context.Background()); ok {
		t.Fatal("unbounded chained clip allowed")
	}
}

func TestCommunityAudioClipSandboxPermissionAndStop(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", base)
	manager := pluginAppManager()
	for _, tc := range []struct {
		id    string
		perms []string
	}{
		{"community.laugh", []string{"audio"}},
		{"community.noaudio", []string{"storage"}},
	} {
		if _, err := manager.Install(photoFixturePackage(t, tc.id, tc.perms), tc.perms); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(base, "installed", "community.laugh", "assets")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "laugh.mp3"), []byte("short mock MP3"), 0644); err != nil {
		t.Fatal(err)
	}
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	api.NewAudioBackend = func() audio.Backend { return &shortAnnouncementBackend{} }
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatal(err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	settings.Services.Games.AllowedGames = []string{"memory"}
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	call := func(method, path, body, token, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Host = "127.0.0.1:8090"
		if token != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	token := func(id string) string {
		w := call("GET", "/plugin-apps/touch?id="+id, "", "", "127.0.0.1:45555")
		if w.Code != 200 {
			t.Fatalf("runner %d %s", w.Code, w.Body.String())
		}
		m := regexp.MustCompile("data-token=\"([a-f0-9]{64})\"").FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing token: %s", w.Body.String())
		}
		return m[1]
	}
	goodToken := token("community.laugh")
	badToken := token("community.noaudio")
	endpoint := "/api/plugin-apps/touch/community.laugh/bridge"
	clipBody := "{\"method\":\"audio.clip\",\"payload\":{\"asset\":\"assets/laugh.mp3\"}}"
	if w := call("POST", endpoint, clipBody, "", "127.0.0.1:45555"); w.Code != 403 {
		t.Fatalf("no token %d", w.Code)
	}
	if w := call("POST", endpoint, clipBody, goodToken, "192.168.249.42:45555"); w.Code != 403 {
		t.Fatalf("nonlocal %d", w.Code)
	}
	if w := call("POST", "/api/plugin-apps/touch/community.noaudio/bridge", clipBody, badToken, "127.0.0.1:45555"); w.Code != 403 {
		t.Fatalf("no audio grant %d", w.Code)
	}
	for _, asset := range []string{"../laugh.mp3", "assets/../../etc/shadow", "assets/laugh.js", "assets/missing.mp3"} {
		request := "{\"method\":\"audio.clip\",\"payload\":{\"asset\":\"" + asset + "\"}}"
		if w := call("POST", endpoint, request, goodToken, "127.0.0.1:45555"); w.Code == 200 {
			t.Fatalf("unsafe clip accepted: %s", asset)
		}
	}
	w := call("POST", endpoint, clipBody, goodToken, "127.0.0.1:45555")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "request_id") {
		t.Fatalf("clip start: %d %s", w.Code, w.Body.String())
	}
	if w := call("POST", endpoint, clipBody, goodToken, "127.0.0.1:45555"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("clip flood %d", w.Code)
	}
	if w := call("POST", endpoint, "{\"method\":\"tts.stop\",\"payload\":{}}", goodToken, "127.0.0.1:45555"); w.Code != 200 {
		t.Fatalf("stop clip %d", w.Code)
	}
	if _, _, busy := communitySpeechGate.status("touch:" + goodToken); busy {
		t.Fatal("clip not stopped")
	}
}
