package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

// recordingBackend plays until the test ends it and notes what it was given.
type recordingBackend struct {
	mu       sync.Mutex
	file     string
	content  string
	volumes  []int
	ended    bool
	closed   bool
	loadFail error
}

func (*recordingBackend) Name() string       { return "recording" }
func (*recordingBackend) Pause(bool) error   { return nil }
func (*recordingBackend) Seek(float64) error { return nil }
func (*recordingBackend) Stop() error        { return nil }
func (b *recordingBackend) Load(_ context.Context, file string, volume int) error {
	content, err := os.ReadFile(file)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.file, b.content, b.volumes = file, string(content), append(b.volumes, volume)
	return errors.Join(err, b.loadFail)
}
func (b *recordingBackend) Volume(volume int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.volumes = append(b.volumes, volume)
	return nil
}
func (b *recordingBackend) Snapshot() (audio.Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return audio.Snapshot{Position: 1, Duration: 60, Ended: b.ended}, nil
}
func (b *recordingBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}
func (b *recordingBackend) end() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ended = true
}

const (
	recordingApp   = "community.buecherkiste"
	recordingOther = "community.fotospass"
	recordingOgg   = "OggS synthetic recording"
)

type recordingRig struct {
	t        *testing.T
	api      *API
	db       *store.Store
	manager  *pluginapps.Manager
	root     string
	tokens   map[string]string
	mu       sync.Mutex
	backends []*recordingBackend
	loadFail error
}

func newRecordingRig(t *testing.T) *recordingRig {
	t.Helper()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	rig := &recordingRig{t: t, manager: pluginAppManager(), root: t.TempDir(), tokens: map[string]string{}}
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", rig.root)
	for id, permissions := range map[string][]string{recordingApp: {"audio", "shared-assets"}, recordingOther: {"shared-assets"}} {
		if _, err := rig.manager.Install(photoFixturePackage(t, id, permissions), permissions); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		recordingApp + "/books/page1.ogg":       recordingOgg,
		recordingApp + "/books/page2.webm":      "\x1a\x45\xdf\xa3 synthetic recording",
		recordingApp + "/books/playlist.ogg":    "#EXTM3U\nhttp://example.invalid/stream\n",
		recordingApp + "/books/song.mp3":        "ID3 synthetic",
		recordingApp + "/private/page1.ogg":     recordingOgg,
		recordingOther + "/accessoires/own.ogg": recordingOgg,
	} {
		file := filepath.Join(rig.root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(rig.root, recordingApp, "private", "page1.ogg"), filepath.Join(rig.root, recordingApp, "books", "link.ogg")); err != nil {
		t.Fatal(err)
	}
	rig.api, rig.db = newTTSTestAPI(t, &fakeTTSEngine{})
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	rig.api.Player = player
	rig.api.NewAudioBackend = func() audio.Backend {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		backend := &recordingBackend{loadFail: rig.loadFail}
		rig.backends = append(rig.backends, backend)
		return backend
	}
	settings, ok, err := rig.db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatal(err)
	}
	settings.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	settings.Services.Games.AllowedGames = []string{"memory"}
	if err := rig.db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		t.Fatal(err)
	}
	handler := rig.api.Handler()
	for _, id := range []string{recordingApp, recordingOther} {
		req := httptest.NewRequest("GET", "/plugin-apps/touch?id="+id, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:45555", "127.0.0.1:8090"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		m := regexp.MustCompile(`data-token="([a-f0-9]{64})"`).FindStringSubmatch(w.Body.String())
		if m == nil {
			t.Fatal("no session", w.Code)
		}
		rig.tokens[id] = m[1]
	}
	t.Cleanup(func() {
		pluginTouchTokens.revokeApp(recordingApp)
		pluginTouchTokens.revokeApp(recordingOther)
	})
	return rig
}

type recordingReply struct {
	Playing, Done, Stopped bool
	State                  string
	RequestID              string `json:"request_id"`
}

func (rig *recordingRig) send(id, token, remote, method, payload string) (int, recordingReply) {
	rig.t.Helper()
	req := httptest.NewRequest("POST", "/api/plugin-apps/touch/"+id+"/bridge", strings.NewReader(`{"method":"audio.recording.`+method+`","payload":`+payload+`}`))
	req.RemoteAddr, req.Host = remote, "127.0.0.1:8090"
	req.Header.Set("X-MuPiBox-Touch-Session", token)
	w := httptest.NewRecorder()
	rig.api.Handler().ServeHTTP(w, req)
	var reply recordingReply
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	return w.Code, reply
}

func (rig *recordingRig) call(method, payload string, want int) recordingReply {
	rig.t.Helper()
	code, reply := rig.send(recordingApp, rig.tokens[recordingApp], "127.0.0.1:45555", method, payload)
	if code != want {
		rig.t.Fatalf("%s %s: got %d, want %d (%+v)", method, payload, code, want, reply)
	}
	return reply
}

func (rig *recordingRig) backend() *recordingBackend {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	if len(rig.backends) == 0 {
		return nil
	}
	return rig.backends[len(rig.backends)-1]
}

func (rig *recordingRig) wait(requestID, want string) {
	rig.t.Helper()
	if got := rig.call("wait", `{"request_id":"`+requestID+`"}`, 200); !got.Done || got.State != want {
		rig.t.Fatalf("end of the recording: %+v, want %s", got, want)
	}
}

// clean fails if a player or a private copy is left behind.
func (rig *recordingRig) clean() {
	rig.t.Helper()
	if b := rig.backend(); b != nil && !b.closed {
		rig.t.Fatal("the player still runs")
	}
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "mupibox-recording-*")); len(left) != 0 {
		rig.t.Fatal("copies left behind: ", left)
	}
}

func TestRecordingPlaysToItsEnd(t *testing.T) {
	rig := newRecordingRig(t)
	if got := rig.call("status", `{}`, 200); got.State != "idle" || got.Playing {
		t.Fatalf("%+v", got)
	}
	first := rig.call("play", `{"path":"books/page1.ogg"}`, 200)
	if len(first.RequestID) != 24 || !first.Playing {
		t.Fatalf("%+v", first)
	}
	b := rig.backend()
	if b.content != recordingOgg || strings.HasPrefix(b.file, rig.root) || b.volumes[0] != 30 {
		t.Fatalf("player got %q from %s at volume %v", b.content, b.file, b.volumes)
	}
	if got := rig.call("status", `{}`, 200); !got.Playing || got.RequestID != first.RequestID {
		t.Fatalf("%+v", got)
	}
	rig.call("play", `{"path":"books/page2.webm"}`, 429) // one voice at a time
	b.end()
	rig.wait(first.RequestID, "completed")
	rig.wait(first.RequestID, "completed") // asking again gives the same answer
	rig.clean()

	time.Sleep(pluginRecordingGap)
	second := rig.call("play", `{"path":"books/page2.webm"}`, 200)
	if got := rig.call("stop", `{"request_id":"`+first.RequestID+`"}`, 200); got.Stopped {
		t.Fatal("a late stop for the last page ended the new one")
	}
	if got := rig.call("stop", `{"request_id":"`+second.RequestID+`"}`, 200); !got.Stopped {
		t.Fatal("not stopped")
	}
	rig.wait(second.RequestID, "stopped")
	rig.clean()
	third := rig.call("play", `{"path":"books/page1.ogg"}`, 200) // at once after a stop
	if got := rig.call("stop", `{}`, 200); !got.Stopped {
		t.Fatal("not stopped without an ID")
	}
	rig.wait(third.RequestID, "stopped")
	if got := rig.call("stop", `{}`, 200); got.Stopped {
		t.Fatal("stopped twice")
	}
	rig.clean()
}

func TestRecordingOnlyFromTheAppsApprovedFolders(t *testing.T) {
	rig := newRecordingRig(t)
	for _, name := range []string{
		"", "private/page1.ogg", "books/../private/page1.ogg", "../" + recordingOther + "/accessoires/own.ogg", "accessoires/own.ogg",
		"/etc/passwd", "books/link.ogg", "books/playlist.ogg", "books/song.mp3", "books/missing.ogg", "books", "http://example.invalid/a.ogg",
	} {
		payload, _ := json.Marshal(map[string]string{"path": name})
		rig.call("play", string(payload), 404)
		rig.call("stop", `{}`, 200)
		time.Sleep(pluginRecordingGap)
	}
	if rig.backend() != nil {
		t.Fatal("a player was started")
	}
	rig.clean()
	token := rig.tokens[recordingApp]
	for _, bad := range []struct{ id, token, remote string }{
		{recordingApp, "", "127.0.0.1:45555"},
		{recordingApp, strings.Repeat("0", 64), "127.0.0.1:45555"},
		{recordingApp, token, "192.0.2.10:45555"},                       // not the display
		{recordingOther, token, "127.0.0.1:45555"},                      // session of another app
		{recordingOther, rig.tokens[recordingOther], "127.0.0.1:45555"}, // no audio permission
	} {
		for _, method := range []string{"play", "stop", "wait", "status"} {
			if code, _ := rig.send(bad.id, bad.token, bad.remote, method, `{"path":"books/page1.ogg"}`); code != 403 {
				t.Fatalf("%s with %+v: got %d", method, bad, code)
			}
		}
	}
	if _, err := rig.manager.AppPermissionGrantsSet(recordingApp, "shared-assets", false); err != nil {
		t.Fatal(err)
	}
	if code, _ := rig.send(recordingApp, token, "127.0.0.1:45555", "play", `{"path":"books/page1.ogg"}`); code != 403 {
		t.Fatal("played after the folder permission was revoked", code)
	}
}

func TestRecordingEndsWithTheAppSession(t *testing.T) {
	rig := newRecordingRig(t)
	rig.call("play", `{"path":"books/page1.ogg"}`, 200)
	pluginTouchTokens.revokeApp(recordingApp)
	rig.clean()
	rig.mu.Lock()
	rig.loadFail = errors.New("synthetic failure")
	rig.mu.Unlock()
}

func TestRecordingReportsAPlayerFailure(t *testing.T) {
	rig := newRecordingRig(t)
	rig.loadFail = errors.New("synthetic failure")
	rig.call("play", `{"path":"books/page1.ogg"}`, 502)
	if got := rig.call("status", `{}`, 200); got.State != "error" || got.Playing {
		t.Fatalf("%+v", got)
	}
	rig.clean()
}

func (rig *recordingRig) parental(quiet bool) {
	rig.t.Helper()
	settings, _, err := rig.db.LoadBoxSettings()
	if err != nil {
		rig.t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	if err := rig.db.SaveBoxSettings(store.NormalizeBoxSettings(settings)); err != nil {
		rig.t.Fatal(err)
	}
	rig.api.parentalRuntimeMu.Lock()
	rig.api.parentalRuntime.QuietNow = quiet
	rig.api.parentalRuntimeMu.Unlock()
}

func TestRecordingStopsWhenBedtimeBegins(t *testing.T) {
	rig := newRecordingRig(t)
	rig.parental(false)
	started := rig.call("play", `{"path":"books/page1.ogg"}`, 200)
	rig.parental(true)
	_, done, state := waitForRecording(rig, started.RequestID)
	if !done || state != "stopped" {
		t.Fatalf("done=%v state=%s", done, state)
	}
	rig.clean()
	rig.call("play", `{"path":"books/page1.ogg"}`, 403)
}

func TestRecordingStopsInStandby(t *testing.T) {
	rig := newRecordingRig(t)
	started := rig.call("play", `{"path":"books/page1.ogg"}`, 200)
	rig.api.standby.mu.Lock()
	rig.api.standby.active = true
	rig.api.standby.mu.Unlock()
	if _, done, state := waitForRecording(rig, started.RequestID); !done || state != "stopped" {
		t.Fatalf("done=%v state=%s", done, state)
	}
	rig.clean()
}

func waitForRecording(rig *recordingRig, requestID string) (string, bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, done := communitySpeechGate.wait(ctx, "touch:"+rig.tokens[recordingApp], requestID)
	return requestID, done, state
}

// Music pauses for a recording and continues afterwards, unless somebody
// changed something meanwhile or it is no longer allowed.
func TestRecordingGivesTheMusicBack(t *testing.T) {
	for _, tc := range []struct {
		name      string
		meanwhile func(*recordingRig)
		want      string
	}{
		{"nothing happened", func(*recordingRig) {}, "playing"},
		{"somebody stopped the music", func(rig *recordingRig) { _ = rig.api.Player.Execute(core.Command{Action: "stop"}) }, "stopped"},
		{"bedtime began", func(rig *recordingRig) { rig.parental(true) }, "paused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRecordingRig(t)
			startSyntheticMusic(t, rig)
			started := rig.call("play", `{"path":"books/page1.ogg"}`, 200)
			if state := rig.api.Player.Status().State; state != "paused" {
				t.Fatal("music during the recording: ", state)
			}
			tc.meanwhile(rig)
			rig.backend().end()
			if _, done, _ := waitForRecording(rig, started.RequestID); !done {
				t.Fatal("no end")
			}
			deadline := time.Now().Add(announcementResumeGap + time.Second)
			for time.Now().Before(deadline) && rig.api.Player.Status().State != "playing" {
				time.Sleep(20 * time.Millisecond)
			}
			if state := rig.api.Player.Status().State; state != tc.want {
				t.Fatalf("music afterwards: %s, want %s", state, tc.want)
			}
		})
	}
}

func startSyntheticMusic(t *testing.T, rig *recordingRig) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "song.mp3"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{Root: dir, Folders: []library.Folder{{ID: "album", Name: "Album", Tracks: []library.Track{{ID: "song", Title: "Song", Path: filepath.Join(dir, "song.mp3")}}}}}
	player, err := core.NewWithInitialVolume(lib, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	rig.api.Player = player
	if err := player.Execute(core.Command{Action: "folder", FolderID: "album"}); err != nil {
		t.Fatal(err)
	}
	if state := player.Status().State; state != "playing" {
		t.Fatal("music does not play: ", state)
	}
}

func TestRecordingCapabilityNeedsBothPermissions(t *testing.T) {
	for _, tc := range []struct {
		permissions []string
		touch, want bool
	}{{[]string{"audio", "shared-assets"}, true, true}, {[]string{"audio", "shared-assets"}, false, false}, {[]string{"audio"}, true, false}, {[]string{"shared-assets"}, true, false}} {
		for _, method := range pluginSDKCapabilityList(tc.permissions, tc.touch)["methods"].([]map[string]any) {
			if name := method["method"].(string); strings.HasPrefix(name, "audio.recording.") && method["available"] != tc.want {
				t.Errorf("%s with %v, display %v: %v", name, tc.permissions, tc.touch, method["available"])
			}
		}
	}
	// The page that hosts the app forwards only the methods it knows.
	for _, capability := range pluginSDKCapabilities {
		if !strings.Contains(pluginAppRunnerScript, `"`+capability.Method+`"`) {
			t.Errorf("the app host does not forward %s", capability.Method)
		}
	}
}

// A paired browser gets the permission and the file, and plays it itself. The
// box, its player and its speech slot stay out of it.
func TestSharedBrowserPlaysRecordingsItself(t *testing.T) {
	rig := newRecordingRig(t)
	bridge := func(id, body string, directories []string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/plugin-apps/share/"+id+"/bridge", strings.NewReader(body))
		w := httptest.NewRecorder()
		rig.api.handlePluginAppBridgeForView(w, req, rig.manager, id, true, directories)
		return w
	}
	play := func(id, file string, directories []string) int {
		return bridge(id, `{"method":"audio.recording.play","payload":{"path":"`+file+`"}}`, directories).Code
	}
	books := []string{"books"}
	for file, want := range map[string]int{
		"books/page1.ogg": 200, "books/page2.webm": 200, "books/playlist.ogg": 404, "books/song.mp3": 404,
		"books/missing.ogg": 404, "books/link.ogg": 404, "private/page1.ogg": 404, "../books/page1.ogg": 404,
	} {
		if got := play(recordingApp, file, books); got != want {
			t.Errorf("%s: %d, want %d", file, got, want)
		}
	}
	if got := play(recordingApp, "books/page1.ogg", nil); got != 403 {
		t.Error("without the approved folders:", got)
	}
	if got := play(recordingOther, "accessoires/own.ogg", []string{"accessoires"}); got != 403 {
		t.Error("without the audio permission:", got)
	}
	for _, method := range []string{"stop", "wait", "status"} { // answered by the browser
		if w := bridge(recordingApp, `{"method":"audio.recording.`+method+`","payload":{}}`, books); w.Code != 403 {
			t.Error(method, w.Code)
		}
	}
	if rig.backend() != nil {
		t.Fatal("the box started a player")
	}
	available := func(id string, directories []string) bool {
		var caps struct {
			Methods []struct {
				Method    string
				Available bool
			}
		}
		if err := json.Unmarshal(bridge(id, `{"method":"host.capabilities"}`, directories).Body.Bytes(), &caps); err != nil {
			t.Fatal(err)
		}
		for _, m := range caps.Methods {
			if m.Method == "audio.recording.play" {
				return m.Available
			}
			if m.Available && (m.Method == "audio.note" || m.Method == "tts.prepare") {
				t.Fatal("box audio offered to a browser:", m.Method)
			}
		}
		return false
	}
	if !available(recordingApp, books) || available(recordingApp, nil) || available(recordingOther, []string{"accessoires"}) {
		t.Fatal("the app cannot tell whether the browser may play")
	}
	settings, _, err := rig.db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.CommunityApps.Enabled = false
	if err := rig.db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := play(recordingApp, "books/page1.ogg", books); got != 403 {
		t.Error("with community apps switched off:", got)
	}
}
