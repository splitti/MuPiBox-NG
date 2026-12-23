package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestPianoMuteGateAsksAboutEveryHundredMilliseconds(t *testing.T) {
	calls := 0
	gate := &pianoMuteGate{check: func() bool { calls++; return false }}
	for range 3 * pianoMuteCheckChunks {
		gate.silent()
	}
	if calls != 3 {
		t.Fatalf("box volume read %d times in %d chunks, want 3", calls, 3*pianoMuteCheckChunks)
	}
	if (*pianoMuteGate)(nil).silent() || (&pianoMuteGate{}).silent() {
		t.Fatal("gate without a volume source must not mute")
	}
}

// At box volume zero the shared app, game and piano stream must be silent,
// and the sound must continue in place when the volume rises again.
func TestAppSoundSilentAtBoxVolumeZero(t *testing.T) {
	player, err := core.New(&library.Library{}, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	a := &API{Player: player}
	p := a.pianoPlayer()
	if p.boxMuted == nil {
		t.Fatal("app sound stream is not connected to the box volume")
	}
	voice, err := newPianoVoiceGain("C4", "piano", 0.5)
	if err != nil {
		t.Fatal(err)
	}
	p.voices = []pianoActiveVoice{voice}
	audible := func(buf []byte) bool { return slices.ContainsFunc(buf, func(b byte) bool { return b != 0 }) }
	buf := make([]byte, pianoChunkFrames*4)

	if err := player.Execute(core.Command{Action: "volume", Value: 20}); err != nil {
		t.Fatal(err)
	}
	gate := &pianoMuteGate{check: p.boxMuted}
	p.nextChunk(buf, gate)
	if !audible(buf) {
		t.Fatal("note silent at box volume 20")
	}

	if err := player.Execute(core.Command{Action: "volume", Value: 0}); err != nil {
		t.Fatal(err)
	}
	gate = &pianoMuteGate{check: p.boxMuted}
	position := p.voices[0].position
	p.nextChunk(buf, gate)
	if audible(buf) {
		t.Fatal("note audible at box volume 0")
	}
	if len(p.voices) == 0 || p.voices[0].position <= position {
		t.Fatal("muted voice stopped advancing")
	}
	if !a.boxVolumeIsZero() || (&API{}).boxVolumeIsZero() {
		t.Fatal("box volume zero detection")
	}
}

// bridgeAudioMethods lists every bridge method that produces or controls
// sound. The test below fails when a new audio or speech method appears in
// the bridge without being added here.
var bridgeAudioMethods = []string{
	"audio.note", "audio.chord", "audio.clip",
	"audio.sample.prepare", "audio.sample.play", "audio.sample.stop", "audio.sample.volume",
	"audio.music.prepare", "audio.music.play", "audio.music.pause", "audio.music.resume",
	"audio.music.hold", "audio.music.restore", "audio.music.stop", "audio.music.volume",
	"audio.recording.play", "audio.recording.stop", "audio.recording.wait", "audio.recording.status",
	"tts.status", "tts.speak", "tts.stop", "tts.wait", "tts.prepare",
}

func TestBridgeAudioMethodListIsComplete(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "plugin_apps_touch.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		clause, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, expr := range clause.List {
			lit, ok := expr.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				continue
			}
			method, _ := strconv.Unquote(lit.Value)
			if (strings.HasPrefix(method, "audio.") || strings.HasPrefix(method, "tts.")) && !slices.Contains(bridgeAudioMethods, method) {
				t.Errorf("bridge method %s is missing from bridgeAudioMethods", method)
			}
		}
		return true
	})
}

// An app without the audio permission must not reach any sound method.
func TestEveryBridgeAudioMethodNeedsAudioPermission(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", base)
	manager := pluginAppManager()
	perms := []string{"storage", "shared-assets"}
	if _, err := manager.Install(photoFixturePackage(t, "community.silent", perms), perms); err != nil {
		t.Fatal(err)
	}
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	settings, found, err := db.LoadBoxSettings()
	if err != nil || !found {
		t.Fatalf("settings %v %v", found, err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	req := httptest.NewRequest("GET", "/plugin-apps/touch?id=community.silent", nil)
	req.RemoteAddr, req.Host = "127.0.0.1:54444", "127.0.0.1:8090"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	match := regexp.MustCompile(`data-token="([a-f0-9]{64})"`).FindStringSubmatch(rec.Body.String())
	if rec.Code != 200 || len(match) != 2 {
		t.Fatalf("runner %d", rec.Code)
	}
	body := `{"note":"C4","notes":[{"note":"C4","instrument":"piano"}],"instrument":"piano","volume":100,"relative":true,` +
		`"asset":"assets/audio/hit.ogg","path":"recordings/a.ogg","text":"Hallo"}`
	for _, method := range bridgeAudioMethods {
		req := httptest.NewRequest("POST", "/api/plugin-apps/touch/community.silent/bridge", strings.NewReader(`{"method":"`+method+`","payload":`+body+`}`))
		req.RemoteAddr, req.Host = "127.0.0.1:54444", "127.0.0.1:8090"
		req.Header.Set("X-MuPiBox-Touch-Session", match[1])
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Errorf("%s without audio permission: %d %s", method, rec.Code, rec.Body.String())
		}
	}
}
