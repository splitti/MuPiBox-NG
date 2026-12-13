package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/store"
)

type liveVolumeSpeechBackend struct {
	audio.Simulated
	volumes chan int
}

func (b *liveVolumeSpeechBackend) Load(_ context.Context, _ string, volume int) error {
	return b.Volume(volume)
}

func (b *liveVolumeSpeechBackend) Volume(volume int) error {
	b.volumes <- volume
	return nil
}

func (*liveVolumeSpeechBackend) Snapshot() (audio.Snapshot, error) {
	return audio.Snapshot{Position: 1, Duration: 30}, nil
}

func TestPluginSpeechFollowsLiveBoxVolume(t *testing.T) {
	player, err := core.NewWithInitialVolume(nil, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	backend := &liveVolumeSpeechBackend{volumes: make(chan int, 8)}
	api := &API{Player: player, NewAudioBackend: func() audio.Backend { return backend }}
	const owner = "touch:test-live-speech-volume"
	run, ok := communitySpeechGate.begin(owner, context.Background())
	if !ok {
		t.Fatal("could not start speech")
	}
	t.Cleanup(func() { communitySpeechGate.stop(owner) })
	if err := api.playPluginSpeech(owner, run, "page.wav"); err != nil {
		t.Fatal(err)
	}
	expectVolume := func(want int) {
		t.Helper()
		select {
		case got := <-backend.volumes:
			if got != want {
				t.Fatalf("speech volume = %d, want %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("speech volume did not reach %d during playback", want)
		}
	}
	expectVolume(30)
	for _, step := range []struct {
		delta float64
		want  int
	}{{10, 40}, {50, 60}, {-80, 0}} {
		if err := player.Execute(core.Command{Action: "volume_delta", Value: step.delta}); err != nil {
			t.Fatal(err)
		}
		expectVolume(step.want)
	}
}

func TestPluginTTSSDKPermissionSettingsAndBounds(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	for _, tc := range []struct {
		id          string
		permissions []string
	}{
		{"community.reader", []string{"audio"}},
		{"community.noaudio", []string{"storage"}},
	} {
		if _, err := manager.Install(photoFixturePackage(t, tc.id, tc.permissions), tc.permissions); err != nil {
			t.Fatal(err)
		}
	}
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	api.NewAudioBackend = func() audio.Backend { return &shortAnnouncementBackend{} }
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings: %v", err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	settings.Services.Games.AllowedGames = []string{"memory"}
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	const host, local, outside = "127.0.0.1:8090", "127.0.0.1:45555", "192.168.249.44:45555"
	call := func(method, path, body, token, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr, req.Host = remote, host
		if token != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	token := func(id string) string {
		w := call("GET", "/plugin-apps/touch?id="+id, "", "", local)
		if w.Code != 200 {
			t.Fatalf("open app %s: %d %s", id, w.Code, w.Body.String())
		}
		match := regexp.MustCompile(`data-token="([a-f0-9]{64})"`).FindStringSubmatch(w.Body.String())
		if len(match) != 2 {
			t.Fatalf("missing touch token for %s", id)
		}
		return match[1]
	}
	audioToken := token("community.reader")
	noAudioToken := token("community.noaudio")
	endpoint := "/api/plugin-apps/touch/community.reader/bridge"
	statusBody := `{"method":"tts.status","payload":{}}`
	if w := call("POST", endpoint, statusBody, "", local); w.Code != 403 {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := call("POST", endpoint, statusBody, audioToken, outside); w.Code != 403 {
		t.Fatalf("LAN spoofed touch route: %d", w.Code)
	}
	if w := call("POST", "/api/plugin-apps/touch/community.noaudio/bridge", statusBody, noAudioToken, local); w.Code != 403 {
		t.Fatalf("TTS status without audio permission: %d", w.Code)
	}
	if w := call("POST", endpoint, statusBody, audioToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("TTS disabled status: %d %s", w.Code, w.Body.String())
	}
	speak := `{"method":"tts.speak","payload":{"text":"Ein kleiner Test."}}`
	if w := call("POST", endpoint, speak, audioToken, local); w.Code != 503 {
		t.Fatalf("disabled speech: %d %s", w.Code, w.Body.String())
	}
	installTestVoice(t, db, "de_DE-reader-medium", "de")
	enableTTSDirectly(t, api, db, "de", "de_DE-reader-medium")
	if w := call("POST", endpoint, statusBody, audioToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":true`) || strings.Contains(w.Body.String(), "api_key") {
		t.Fatalf("available status: %d %s", w.Code, w.Body.String())
	}
	for _, invalid := range []string{
		`{"method":"tts.speak","payload":{"text":" "}}`,
		`{"method":"tts.speak","payload":{"text":"` + strings.Repeat("ä", 601) + `"}}`,
		`{"method":"tts.speak","payload":{"text":"a\u0000b"}}`,
	} {
		if w := call("POST", endpoint, invalid, audioToken, local); w.Code != 400 {
			t.Fatalf("invalid speech accepted: %d %s", w.Code, w.Body.String())
		}
	}
	if w := call("POST", endpoint, speak, audioToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"speaking":true`) {
		t.Fatalf("text not spoken via configured TTS: %d %s", w.Code, w.Body.String())
	}
	if w := call("POST", endpoint, speak, audioToken, local); w.Code != http.StatusTooManyRequests {
		t.Fatalf("speech flood not rate-limited: %d %s", w.Code, w.Body.String())
	}
	// Stop and wait are bound to the calling touch session.
	if w := call("POST", "/api/plugin-apps/touch/community.noaudio/bridge", `{"method":"tts.stop","payload":{}}`, noAudioToken, local); w.Code != 403 {
		t.Fatalf("stop without audio grant: %d", w.Code)
	}
	otherToken := token("community.reader")
	if w := call("POST", endpoint, `{"method":"tts.stop","payload":{}}`, otherToken, local); w.Code != 200 {
		t.Fatalf("stop from separate session: %d", w.Code)
	}
	if _, _, busy := communitySpeechGate.status("touch:" + audioToken); !busy {
		t.Fatal("a different app session stopped the active clip")
	}
	if w := call("POST", endpoint, `{"method":"tts.stop","payload":{}}`, audioToken, local); w.Code != 200 {
		t.Fatalf("stop own clip: %d", w.Code)
	}
	if _, _, busy := communitySpeechGate.status("touch:" + audioToken); busy {
		t.Fatal("own speech still active after stop")
	}
	if w := call("POST", endpoint, speak, audioToken, local); w.Code != 200 {
		t.Fatalf("immediate speak after explicit stop: %d %s", w.Code, w.Body.String())
	}
	current := call("POST", endpoint, statusBody, audioToken, local)
	id := regexp.MustCompile(`"request_id":"([a-f0-9]{24})"`).FindStringSubmatch(current.Body.String())
	if len(id) != 2 {
		t.Fatalf("missing playback request ID: %s", current.Body.String())
	}
	if w := call("POST", endpoint, `{"method":"tts.wait","payload":{"request_id":"`+id[1]+`"}}`, otherToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Fatalf("cross-session wait leaked playback: %d %s", w.Code, w.Body.String())
	}
	call("POST", endpoint, `{"method":"tts.stop","payload":{}}`, audioToken, local)
	if w := call("POST", endpoint, `{"method":"tts.wait","payload":{"request_id":"`+id[1]+`"}}`, audioToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Fatalf("stopped speech wait result: %d %s", w.Code, w.Body.String())
	}
	settings, _, _ = db.LoadBoxSettings()
	settings.TTS.PreRenderingEnabled = false
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	if w := call("POST", endpoint, `{"method":"tts.prepare","payload":{"text":"Nächste Seite"}}`, audioToken, local); w.Code != 409 {
		t.Fatalf("prefetch with disabled pre-rendering: %d %s", w.Code, w.Body.String())
	}
	settings, _, _ = db.LoadBoxSettings()
	settings.TTS.PreRenderingEnabled = true
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	if w := call("POST", endpoint, `{"method":"tts.prepare","payload":{"text":"Nächste Seite"}}`, audioToken, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"queued":true`) {
		t.Fatalf("prefetch with enabled pre-rendering: %d %s", w.Code, w.Body.String())
	}
	if _, _, busy := communitySpeechGate.status("touch:" + audioToken); busy {
		t.Fatal("prefetch must not launch playback")
	}
	if !strings.Contains(pluginAppRunnerScript, `"tts.speak"`) || !strings.Contains(pluginAppRunnerScript, `"tts.stop"`) || !strings.Contains(pluginAppRunnerScript, `"tts.prepare"`) || !strings.Contains(pluginAppBridgeScript, `method==="tts.speak"?50000`) {
		t.Fatal("TTS method missing or 8-second iframe timeout still applies")
	}
}

func TestPluginSpeechHandoffPreventsMediaResumeBetweenPages(t *testing.T) {
	const owner = "touch:test-handoff-between-pages"
	first, ok := communitySpeechGate.begin(owner, context.Background())
	if !ok {
		t.Fatal("first speech should start")
	}
	token := &ttsPlaybackInterruption{}
	first.interruption = token // simulate a playback that was paused by page one
	communitySpeechGate.finish(owner, first, "completed")
	// SDK stop after the last page's completion must reset the rate limiter,
	// without discarding the pending original playback interruption.
	communitySpeechGate.stop(owner)
	second, ok := communitySpeechGate.begin(owner, context.Background())
	if !ok {
		t.Fatal("second page should start without a cooldown")
	}
	api := &API{NewAudioBackend: func() audio.Backend { return &shortAnnouncementBackend{} }}
	if err := api.playPluginSpeech(owner, second, "clip.wav"); err != nil {
		t.Fatal(err)
	}
	if second.interruption != token {
		t.Fatal("next page did not inherit the original media-pause token")
	}
	communitySpeechGate.stop(owner)
	// The previous page's timer must never resume the inherited token.
	communitySpeechGate.mu.Lock()
	_, stillPending := communitySpeechGate.pending[owner]
	communitySpeechGate.mu.Unlock()
	if stillPending {
		t.Fatal("handoff token was not claimed")
	}
}
