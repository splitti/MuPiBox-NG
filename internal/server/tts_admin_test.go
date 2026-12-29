package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// fakeTTSEngine is a minimal tts.Engine double: it never shells out, so
// these tests exercise the admin HTTP layer and the generation state
// machine without depending on Piper being installed.
type fakeTTSEngine struct{ delay time.Duration }

func (e *fakeTTSEngine) Name() string    { return "fake" }
func (e *fakeTTSEngine) Version() string { return "1.0" }
func (e *fakeTTSEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text, outPath string, backgroundCPUPercent int) error {
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	return os.WriteFile(outPath, []byte("wav:"+text), 0600)
}

type shortAnnouncementBackend struct {
	start  time.Time
	loaded bool
	paused bool
}

func (*shortAnnouncementBackend) Name() string { return "short-announcement" }
func (b *shortAnnouncementBackend) Load(_ context.Context, _ string, _ int) error {
	b.start = time.Now()
	b.loaded = true
	b.paused = false
	return nil
}
func (b *shortAnnouncementBackend) Pause(v bool) error { b.paused = v; return nil }
func (*shortAnnouncementBackend) Volume(int) error     { return nil }
func (*shortAnnouncementBackend) Seek(float64) error   { return nil }
func (b *shortAnnouncementBackend) Snapshot() (audio.Snapshot, error) {
	position := 0.0
	if b.loaded && !b.paused && time.Since(b.start) >= 25*time.Millisecond {
		position = 0.025
	}
	// Emulate mpv --keep-open=yes on the Pi: position reaches duration while
	// eof-reached may remain false.
	return audio.Snapshot{Position: position, Duration: 0.025, Ended: false, Paused: b.paused}, nil
}
func (b *shortAnnouncementBackend) Stop() error  { b.loaded = false; return nil }
func (b *shortAnnouncementBackend) Close() error { return b.Stop() }

type fakeTTSSpotifyPlayback struct {
	mu          sync.Mutex
	status      spotify.Status
	pauseCalls  int
	resumeCalls int
}

func (f *fakeTTSSpotifyPlayback) FetchStatus(context.Context) (spotify.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}
func (f *fakeTTSSpotifyPlayback) Play(context.Context, string, string) error { return nil }
func (f *fakeTTSSpotifyPlayback) Pause(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pauseCalls++
	f.status.Paused = true
	return nil
}
func (f *fakeTTSSpotifyPlayback) Resume(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resumeCalls++
	f.status.Paused = false
	return nil
}
func (*fakeTTSSpotifyPlayback) Next(context.Context) error           { return nil }
func (*fakeTTSSpotifyPlayback) Previous(context.Context) error       { return nil }
func (*fakeTTSSpotifyPlayback) Seek(context.Context, int64) error    { return nil }
func (*fakeTTSSpotifyPlayback) SetVolume(context.Context, int) error { return nil }
func (f *fakeTTSSpotifyPlayback) Client() spotify.PlaybackClient     { return f }
func (f *fakeTTSSpotifyPlayback) Status() spotify.Status {
	s, _ := f.FetchStatus(context.Background())
	return s
}
func (*fakeTTSSpotifyPlayback) OnEvent(func(string, spotify.Status)) {}
func (*fakeTTSSpotifyPlayback) Run(context.Context)                  {}

func newTTSTestAPI(t *testing.T, engine tts.Engine) (*API, *store.Store) {
	t.Helper()
	api, db, _ := newTTSTestAPIWithCacheDir(t, engine)
	return api, db
}

func newTTSTestAPIWithCacheDir(t *testing.T, engine tts.Engine) (*API, *store.Store, string) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", TTS: store.TTSSettings{Language: "de", BackgroundCPUPercent: 30}, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}
	if _, err := db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	manager := tts.NewManager(db, engine, cacheDir, nil, nil)
	manager.Start()
	t.Cleanup(manager.Stop)
	lib := &library.Library{Root: t.TempDir(), Folders: []library.Folder{}}
	return &API{Store: db, Library: lib, TTSManager: manager, NewAudioBackend: func() audio.Backend { return &audio.Simulated{} }}, db, cacheDir
}

func installTestVoice(t *testing.T, db *store.Store, id, language string) {
	t.Helper()
	if err := db.UpsertTTSVoice(store.TTSVoice{
		ID: id, Engine: "fake", Language: language, VoiceFamily: "test", Quality: "medium",
		DisplayName: id, ModelPath: "/models/" + id + ".onnx", ConfigPath: "/models/" + id + ".onnx.json",
		License: "CC0", SourceURL: "https://example.invalid", Available: true,
	}); err != nil {
		t.Fatal(err)
	}
}

// enableTTSDirectly switches the TTS generation directly against the
// store and starts the manager, bypassing PUT /api/admin/tts/config
// entirely -- same rationale TestRegisterRadioSpeechStopsWhenContextIsCancelled
// already documents: that HTTP handler kicks off its own async background
// registration work (RegisterAllSpeakableContent, and since Phase 11
// hardware-acceptance round 2 also RegisterDynamicSpeechPhrases, see
// tts_admin.go), which races a test's own foreground, narrowly-scoped
// registration call against unrelated background jobs landing in the
// same generation. Tests that want to exercise a single specific
// registration path in isolation should enable TTS this way instead of
// through the HTTP endpoint.
func enableTTSDirectly(t *testing.T, api *API, db *store.Store, language, voiceID string) store.TTSGeneration {
	t.Helper()
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load TTS test settings: ok=%v err=%v", ok, err)
	}
	settings.TTS.Enabled = true
	settings.TTS.Language = language
	settings.TTS.VoiceID = voiceID
	settings.TTS.Provider = api.TTSManager.EngineName()
	settings.TTS.PreRenderingEnabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatalf("save TTS test settings: %v", err)
	}
	gen, err := db.SwitchTTSGeneration(language, voiceID, api.TTSManager.EngineName(), api.TTSManager.EngineVersion(), "{}", 30, nil)
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

func ttsRequest(t *testing.T, h http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// adminSessionForTest configures an Admin password on h's box and returns a
// valid session cookie -- for tests that call an admin endpoint requiring
// protection (see API.requireAdminProtected / MuPiBox-NG review finding
// SEC-001), which also makes every other /api/admin/* request on h need a
// session from this point on (see API.authorizeRequest).
func adminSessionForTest(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	if w := ttsRequest(t, h, http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`); w.Code != http.StatusOK {
		t.Fatalf("set admin password: %d %s", w.Code, w.Body.String())
	}
	w := ttsRequest(t, h, http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("admin login: %d %s", w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			return cookie
		}
	}
	t.Fatal("admin login did not return a session cookie")
	return nil
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestTTSStatusReportsUnavailableWithoutManager(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", TTS: store.TTSSettings{Language: "de"}, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/tts/status", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var status ttsStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.Available || status.WorkerRunning {
		t.Fatalf("expected a fully inactive status without a manager: %#v", status)
	}
}

func TestTTSConfigRejectsUnknownVoice(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"does-not-exist","background_cpu_percent":30}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown voice, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSConfigRejectsVoiceLanguageMismatch(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"fr-FR","voice_id":"de-voice","background_cpu_percent":30}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for language/voice mismatch, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSConfigRejectsOutOfRangeCPUPercent(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":150}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range cpu percent, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSConfigChangeReturnsWithoutWaitingForRebuild(t *testing.T) {
	// A slow engine simulates a large library rebuild; the PUT must still
	// return quickly because it only starts the generation, it never waits
	// for the background worker to finish rendering it.
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 2 * time.Second})
	installTestVoice(t, db, "de-voice", "de-DE")
	start := time.Now()
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`)
	elapsed := time.Since(start)
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("PUT /api/admin/tts/config must not block on rebuild, took %v", elapsed)
	}
	// With no seed jobs the generation is free to activate immediately --
	// that is correct (nothing to wait for), the point of this test is that
	// the HTTP handler itself never blocks on the worker regardless.
	if _, ok, err := db.CurrentTTSGeneration(); err != nil || !ok {
		t.Fatalf("expected a current generation right after the switch: ok=%v err=%v", ok, err)
	}
}

func TestTTSConfigEnableThenCPUOnlyChangeKeepsSameGeneration(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("initial enable failed: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		g, _, err := db.CurrentTTSGeneration()
		return err == nil && g.Status == store.GenerationActive
	})
	before, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":55}`)
	if w.Code != 200 {
		t.Fatalf("cpu-only change failed: %d %s", w.Code, w.Body.String())
	}
	after, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID {
		t.Fatalf("a cpu-only change must not create a new generation: before=%d after=%d", before.ID, after.ID)
	}
	if after.BackgroundCPUPercent != 55 {
		t.Fatalf("expected the cpu percent to update in place, got %d", after.BackgroundCPUPercent)
	}
}

func TestTTSConfigLanguageChangeMarksPreviousGenerationStale(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	installTestVoice(t, db, "nl-voice", "nl-NL")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("initial enable failed: %d %s", w.Code, w.Body.String())
	}
	first, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"nl-NL","voice_id":"nl-voice","background_cpu_percent":30}`)
	if w.Code != 200 {
		t.Fatalf("language switch failed: %d %s", w.Code, w.Body.String())
	}
	// The old generation must never remain the current/serving one again; it
	// may already have progressed from stale to purging by the time we
	// check, since an idle worker purges promptly -- both are correct.
	if stale, ok, err := db.GetTTSGeneration(first.ID); err != nil || (ok && stale.Status != store.GenerationStale && stale.Status != store.GenerationPurging) {
		t.Fatalf("expected the previous generation to be stale/purging/gone, not still current: %#v ok=%v err=%v", stale, ok, err)
	}
	second, _, err := db.CurrentTTSGeneration()
	if err != nil || second.ID == first.ID || second.Language != "nl-NL" {
		t.Fatalf("expected a new current generation for nl-NL: %#v err=%v", second, err)
	}
}

func TestTTSConfigDisableStopsWorker(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	if !api.TTSManager.Running() {
		t.Fatal("expected worker running after enable")
	}
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":false,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`)
	if w.Code != 200 {
		t.Fatalf("disable failed: %d %s", w.Code, w.Body.String())
	}
	if api.TTSManager.Running() {
		t.Fatal("expected worker stopped after disable")
	}
}

func TestTTSVoicesListsManifestWithInstalledFlag(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/tts/voices?language=de-DE", "")
	if w.Code != 200 {
		t.Fatalf("voices status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Voices []struct {
			ID        string `json:"id"`
			Language  string `json:"language"`
			Installed bool   `json:"installed"`
			Available bool   `json:"available"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Voices) == 0 {
		t.Fatal("expected at least one manifest voice for de-DE")
	}
	for _, v := range resp.Voices {
		if v.Language != "de-DE" {
			t.Fatalf("language filter leaked a non-de-DE voice: %#v", v)
		}
		if v.Installed || v.Available {
			t.Fatalf("no voice should be marked installed before syncing the store: %#v", v)
		}
	}
	installTestVoice(t, db, resp.Voices[0].ID, "de-DE")
	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/tts/voices?language=de-DE", "")
	json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.Voices[0].Installed || !resp.Voices[0].Available {
		t.Fatalf("expected the installed voice to be reported installed+available: %#v", resp.Voices[0])
	}
}

func TestTTSTestEndpointWorksWithoutSavedConfig(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/test", `{"text":"Hallo! Ich bin deine MuPiBox.","voice_id":"de-voice","language":"de-DE"}`)
	if w.Code != 200 {
		t.Fatalf("test status=%d body=%s", w.Code, w.Body.String())
	}
	if _, ok, err := db.CurrentTTSGeneration(); err != nil || ok {
		t.Fatalf("voice test must not create a production generation: ok=%v err=%v", ok, err)
	}
}

func TestTTSTestEndpointRejectsUnavailableVoice(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/test", `{"text":"Hallo","voice_id":"missing"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an unavailable voice, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSTestEndpointUnavailableWithoutManager(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/tts/test", `{"text":"Hallo"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without a manager, got %d: %s", w.Code, w.Body.String())
	}
}

// announcementRecorder records the one-shot announcement segments so tests
// assert the chime/speech sequence and the resume gap causally, instead of
// relying on the sum of internal sleeps (which silently changed when the
// notification chime was introduced and depended on the chime asset being
// found from the test's working directory).
type announcementRecorder struct {
	mu        sync.Mutex
	loads     []string
	lastClose time.Time
}

type recordingAnnouncementBackend struct {
	shortAnnouncementBackend
	rec *announcementRecorder
}

func (b *recordingAnnouncementBackend) Load(ctx context.Context, path string, volume int) error {
	b.rec.mu.Lock()
	b.rec.loads = append(b.rec.loads, filepath.Base(path))
	b.rec.mu.Unlock()
	return b.shortAnnouncementBackend.Load(ctx, path, volume)
}

func (b *recordingAnnouncementBackend) Close() error {
	b.rec.mu.Lock()
	b.rec.lastClose = time.Now()
	b.rec.mu.Unlock()
	return b.shortAnnouncementBackend.Close()
}

func (r *announcementRecorder) state() ([]string, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.loads...), r.lastClose
}

// newSpeakTestPlayer returns a TTS-enabled API whose local player is actively
// playing, with every announcement segment recorded.
func newSpeakTestPlayer(t *testing.T) (*API, *core.Controller, *announcementRecorder) {
	t.Helper()
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	rec := &announcementRecorder{}
	api.NewAudioBackend = func() audio.Backend { return &recordingAnnouncementBackend{rec: rec} }
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	dir := t.TempDir()
	folder := dir + "/Album"
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder+"/track.wav", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = player.Close() })
	api.Player = player
	if err := player.Execute(core.Command{Action: "folder", FolderID: lib.Folders[0].ID}); err != nil {
		t.Fatal(err)
	}
	if player.Status().State != "playing" {
		t.Fatalf("expected music to be playing, got %q", player.Status().State)
	}
	return api, player, rec
}

// waitForResume polls the player and returns when it plays again.
func waitForResume(t *testing.T, player *core.Controller, timeout time.Duration) time.Time {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if player.Status().State == "playing" {
			return time.Now()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("music did not resume within %s, state %q", timeout, player.Status().State)
	return time.Time{}
}

// TTS is a temporary interruption, not a new player state: whatever was
// actively playing must pause for a spoken message (chime, then speech) and
// continue only notificationResumeGap after the message has ended.
func TestSpeakPausesAndAutoResumesRunningMusic(t *testing.T) {
	api, player, rec := newSpeakTestPlayer(t)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/speak", `{"text":"Hallo, das ist ein Test mit Umlauten: äöüß."}`)
	if w.Code != 200 {
		t.Fatalf("speak status=%d body=%s", w.Code, w.Body.String())
	}
	if player.Status().State != "paused" {
		t.Fatalf("expected music paused for the announcement, got %q", player.Status().State)
	}
	resumedAt := waitForResume(t, player, 5*time.Second)
	loads, lastClose := rec.state()
	if len(loads) != 2 || !strings.HasPrefix(loads[0], "notification_") || strings.HasPrefix(loads[1], "notification_") {
		t.Fatalf("a message must play the notification chime, then the speech; got %v", loads)
	}
	if gap := resumedAt.Sub(lastClose); gap < notificationResumeGap {
		t.Fatalf("music resumed %s after the message ended, want at least %s", gap, notificationResumeGap)
	}
}

// Tap-to-speak (a pre-registered speech source such as a category name) is
// navigation speech: no notification chime, and playback resumes only
// announcementResumeGap after the clip.
func TestSpeakNavigationSpeechSkipsNotificationChime(t *testing.T) {
	api, player, rec := newSpeakTestPlayer(t)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/speak", `{"source_type":"category","source_ref":"music","text":"Musik"}`)
	if w.Code != 200 {
		t.Fatalf("speak status=%d body=%s", w.Code, w.Body.String())
	}
	if player.Status().State != "paused" {
		t.Fatalf("expected music paused for the spoken name, got %q", player.Status().State)
	}
	resumedAt := waitForResume(t, player, 5*time.Second)
	loads, lastClose := rec.state()
	if len(loads) != 1 || strings.HasPrefix(loads[0], "notification_") {
		t.Fatalf("navigation speech must play only the spoken clip, got %v", loads)
	}
	if gap := resumedAt.Sub(lastClose); gap < announcementResumeGap {
		t.Fatalf("music resumed %s after the clip ended, want at least %s", gap, announcementResumeGap)
	}
}

func TestTTSDoesNotResumePlaybackThatWasAlreadyPaused(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	api.NewAudioBackend = func() audio.Backend { return &shortAnnouncementBackend{} }
	dir := t.TempDir()
	folder := dir + "/Album"
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder+"/track.wav", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = player.Close() })
	api.Player = player
	if err := player.Execute(core.Command{Action: "folder", FolderID: lib.Folders[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if err := api.playTestClip("test.wav", func() {}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if player.Status().State != "paused" {
		t.Fatalf("pre-paused playback must stay paused, got %q", player.Status().State)
	}
}

func TestTTSAutoResumesSpotifyWhenItWasPlaying(t *testing.T) {
	spotifyPlayback := &fakeTTSSpotifyPlayback{status: spotify.Status{
		Connected: true, Paused: false, Stopped: false, Track: &spotify.Track{URI: "spotify:track:test"},
	}}
	api := &API{
		Spotify:         spotifyPlayback,
		NewAudioBackend: func() audio.Backend { return &shortAnnouncementBackend{} },
	}
	if err := api.playTestClip("test.wav", func() {}); err != nil {
		t.Fatal(err)
	}
	status := spotifyPlayback.Status()
	if !status.Paused || spotifyPlayback.pauseCalls != 1 {
		t.Fatalf("Spotify was not paused for TTS: status=%#v pauseCalls=%d", status, spotifyPlayback.pauseCalls)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		spotifyPlayback.mu.Lock()
		defer spotifyPlayback.mu.Unlock()
		return spotifyPlayback.resumeCalls == 1 && !spotifyPlayback.status.Paused
	})
}

func TestTTSRecoversAfterSimulatedRestartDuringLanguageSwitch(t *testing.T) {
	api, db, cacheDir := newTTSTestAPIWithCacheDir(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash mid-render: a job stuck in "running" because the
	// process died before completing it.
	if err := db.EnqueueTTSJob(gen.ID, store.TTSJobSeed{Priority: store.JobPriorityHigh, SourceType: "system", NormalizedText: "stuck", TextHash: "stuck-hash"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.DequeueNextTTSJob(gen.ID); err != nil {
		t.Fatal(err)
	}
	api.TTSManager.Stop() // simulate the old process's worker being gone

	// A brand-new Manager against the same store and cache directory
	// simulates a process restart.
	restarted := tts.NewManager(db, &fakeTTSEngine{}, cacheDir, nil, nil)
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.HighRunning != 0 {
		t.Fatalf("expected the stuck job requeued (not left running) after recovery: %#v err=%v", counts, err)
	}
	restarted.Start()
	defer restarted.Stop()
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.HighPending == 0 && c.HighRunning == 0
	})
}

func TestTTSConcurrentConfigPUTsLeaveExactlyOneCurrentGeneration(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	installTestVoice(t, db, "nl-voice", "nl-NL")
	bodies := []string{
		`{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`,
		`{"enabled":true,"language":"nl-NL","voice_id":"nl-voice","background_cpu_percent":30}`,
	}
	var wg sync.WaitGroup
	codes := make([]int, len(bodies))
	for i, body := range bodies {
		wg.Add(1)
		go func(i int, body string) {
			defer wg.Done()
			codes[i] = ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", body).Code
		}(i, body)
	}
	wg.Wait()
	for _, code := range codes {
		if code != 200 {
			t.Fatalf("expected both concurrent PUTs to succeed, got codes=%v", codes)
		}
	}
	currentSet, err := db.ListCurrentTTSGenerations()
	if err != nil {
		t.Fatal(err)
	}
	if len(currentSet) != 1 {
		t.Fatalf("expected exactly one non-stale generation after concurrent switches, got %#v", currentSet)
	}
	current, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("expected a well-defined current generation: ok=%v err=%v", ok, err)
	}
	if current.ID != currentSet[0].ID {
		t.Fatalf("current pointer mismatch: pointer=%d non-stale=%d", current.ID, currentSet[0].ID)
	}
}

func TestTTSCacheRebuildCreatesNewGenerationWithoutBlocking(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 2 * time.Second})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	first, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/rebuild", "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("rebuild status=%d body=%s", w.Code, w.Body.String())
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("rebuild must not block on rendering, took %v", elapsed)
	}
	second, _, err := db.CurrentTTSGeneration()
	if err != nil || second.ID == first.ID {
		t.Fatalf("expected a new generation after rebuild: first=%d second=%#v err=%v", first.ID, second, err)
	}
}

func TestTTSCacheRebuildRequiresConfiguredTTS(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/rebuild", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 when tts is not configured yet, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSCacheCleanupRemovesStaleGenerationButKeepsCurrent(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	installTestVoice(t, db, "nl-voice", "nl-NL")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	first, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"nl-NL","voice_id":"nl-voice","background_cpu_percent":30}`); w.Code != 200 {
		t.Fatalf("switch failed: %d %s", w.Code, w.Body.String())
	}
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/cleanup", "")
	if w.Code != 200 {
		t.Fatalf("cleanup status=%d body=%s", w.Code, w.Body.String())
	}
	if _, ok, err := db.GetTTSGeneration(first.ID); err != nil || ok {
		t.Fatalf("expected the stale generation to be gone after cleanup: ok=%v err=%v", ok, err)
	}
	if current, ok, err := db.CurrentTTSGeneration(); err != nil || !ok || current.Language != "nl-NL" {
		t.Fatalf("cleanup must not touch the current generation: %#v ok=%v err=%v", current, ok, err)
	}
}

func TestExistingAdminSettingsEndpointStillWorksAlongsideTTSRoutes(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/settings", "")
	if w.Code != 200 {
		t.Fatalf("existing settings endpoint broke: %d %s", w.Code, w.Body.String())
	}
	var settings store.BoxSettings
	if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil || settings.Language != "de" {
		t.Fatalf("unexpected settings payload: %#v err=%v", settings, err)
	}
	_ = db
}

type volumeCaptureAnnouncementBackend struct {
	shortAnnouncementBackend
	loadedVolume int
}

func (b *volumeCaptureAnnouncementBackend) Load(ctx context.Context, path string, volume int) error {
	b.loadedVolume = volume
	return b.shortAnnouncementBackend.Load(ctx, path, volume)
}

func TestTTSUsesCurrentPlayerVolume(t *testing.T) {
	lib := &library.Library{}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = player.Close() })
	if err := player.Execute(core.Command{Action: "volume", Value: 17}); err != nil {
		t.Fatal(err)
	}

	announcement := &volumeCaptureAnnouncementBackend{}
	api := &API{
		Player:          player,
		NewAudioBackend: func() audio.Backend { return announcement },
	}
	if err := api.playTestClip("test.wav", func() {}); err != nil {
		t.Fatal(err)
	}
	if announcement.loadedVolume != 17 {
		t.Fatalf("TTS volume=%d want current player volume 17", announcement.loadedVolume)
	}
}

func TestTTSRespectsMutedPlayerVolume(t *testing.T) {
	lib := &library.Library{}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = player.Close() })
	if err := player.Execute(core.Command{Action: "volume", Value: 0}); err != nil {
		t.Fatal(err)
	}

	announcement := &volumeCaptureAnnouncementBackend{}
	api := &API{
		Player:          player,
		NewAudioBackend: func() audio.Backend { return announcement },
	}
	if err := api.playTestClip("test.wav", func() {}); err != nil {
		t.Fatal(err)
	}
	if announcement.loadedVolume != 0 {
		t.Fatalf("TTS volume=%d want muted player volume 0", announcement.loadedVolume)
	}
}

func TestNotificationSpeechVolumeBoostAndMute(t *testing.T) {
	lib := &library.Library{}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api := &API{Player: player}
	for _, tc := range []struct{ current, want int }{{0, 0}, {10, 17}, {20, 34}, {40, 60}, {60, 60}} {
		if err := player.Execute(core.Command{Action: "volume", Value: float64(tc.current)}); err != nil {
			t.Fatal(err)
		}
		if got := api.notificationSpeechVolume(); got != tc.want {
			t.Errorf("volume %d: got %d want %d", tc.current, got, tc.want)
		}
	}
}

func TestNotificationChimeVolumeBoostAndMute(t *testing.T) {
	lib := &library.Library{}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api := &API{Player: player}
	for _, tc := range []struct{ current, want int }{{0, 0}, {10, 20}, {20, 40}, {30, 60}, {60, 60}} {
		if err := player.Execute(core.Command{Action: "volume", Value: float64(tc.current)}); err != nil {
			t.Fatal(err)
		}
		if got := api.notificationChimeVolume(); got != tc.want {
			t.Errorf("volume %d: got %d want %d", tc.current, got, tc.want)
		}
	}
}

// Reading names over the music: the spoken clip plays, nothing is paused.
func TestSpeakKeepMusicDoesNotPause(t *testing.T) {
	api, player, rec := newSpeakTestPlayer(t)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/speak", `{"source_type":"category","source_ref":"music","text":"Musik","keep_music":true}`)
	if w.Code != 200 {
		t.Fatalf("speak status=%d body=%s", w.Code, w.Body.String())
	}
	if player.Status().State != "playing" {
		t.Fatalf("music must keep playing, got %q", player.Status().State)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if loads, closed := rec.state(); len(loads) == 1 && !closed.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the clip was not played to its end")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if player.Status().State != "playing" {
		t.Fatalf("music changed after the clip: %q", player.Status().State)
	}
}

// A second name replaces the first; the music comes back once, after the last.
func TestSpokenNamesReplaceEachOther(t *testing.T) {
	for _, keep := range []string{"false", "true"} {
		api, player, _ := newSpeakTestPlayer(t)
		handler := api.Handler()
		say := func(text string) {
			w := ttsRequest(t, handler, http.MethodPost, "/api/speak", `{"source_type":"category","source_ref":"`+text+`","text":"`+text+`","keep_music":`+keep+`}`)
			if w.Code != 200 {
				t.Fatalf("speak status=%d body=%s", w.Code, w.Body.String())
			}
		}
		say("eins")
		api.nameClipMu.Lock()
		first := api.nameClipRunning
		api.nameClipMu.Unlock()
		say("zwei")
		select {
		case <-first.stop:
		default:
			t.Fatal("the first name still runs")
		}
		if keep == "false" && player.Status().State != "paused" {
			t.Fatalf("music plays under the second name: %q", player.Status().State)
		}
		deadline := time.Now().Add(8 * time.Second)
		for {
			api.nameClipMu.Lock()
			done := api.nameClipRunning == nil
			api.nameClipMu.Unlock()
			if done {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the second name never ended")
			}
			time.Sleep(50 * time.Millisecond)
		}
		if player.Status().State != "playing" {
			t.Fatalf("keep=%s: music did not come back: %q", keep, player.Status().State)
		}
	}
}
