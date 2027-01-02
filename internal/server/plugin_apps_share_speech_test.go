package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/store"
)

// heldTTSEngine tells when it starts and, while held, waits to be released.
type heldTTSEngine struct {
	fakeTTSEngine
	hold    atomic.Bool
	started chan string
	release chan struct{}
}

func (e *heldTTSEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text, outPath string, cpu int) error {
	if e.hold.Load() {
		e.started <- text
		<-e.release
	}
	return e.fakeTTSEngine.Synthesize(ctx, voice, text, outPath, cpu)
}

// A paired browser gets the spoken text as a file and plays it itself. The box
// stays silent, and the session and the permission decide on every call.
func TestSharedBrowserSpeaksItself(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	app, err := manager.Install(examplePluginPayload(t, `["storage","audio"]`), []string{"storage", "audio"})
	if err != nil {
		t.Fatal(err)
	}
	engine := &heldTTSEngine{started: make(chan string, 8), release: make(chan struct{})}
	api, db := newTTSTestAPI(t, engine)
	api.NewAudioBackend = func() audio.Backend {
		t.Error("the box started a player")
		return &audio.Simulated{}
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Games.Enabled, settings.Services.CommunityApps.Enabled = true, true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	const password = "synthetic-admin-password7"
	hash, err := hashAdminPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	const origin = "https://mupibox.local"
	h := api.Handler()
	send := func(method, path, body, requestOrigin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:40000"
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	call := func(method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := send(method, path, body, origin, cookie)
		if w.Code != want {
			t.Fatalf("%s %s %.60s: got %d, want %d: %s", method, path, body, w.Code, want, w.Body.String())
		}
		return w
	}
	admin := call("POST", "/api/admin/login", `{"password":"`+password+`"}`, nil, 200).Result().Cookies()[0]
	adminRoute, view := "/api/admin/plugin-apps/"+app.ID+"/web-share", pluginSharePath(app.ID)
	pair := func() *http.Cookie {
		t.Helper()
		var qr struct{ URL string }
		if err := json.Unmarshal(call("POST", adminRoute, "{}", admin, 200).Body.Bytes(), &qr); err != nil {
			t.Fatal(err)
		}
		link, err := url.Parse(qr.URL)
		if err != nil {
			t.Fatal(err)
		}
		return call("POST", view+"/join", `{"code":"`+link.Fragment+`"}`, nil, 204).Result().Cookies()[0]
	}
	paired := pair()
	speech, hello := view+"/speech", `{"text":" Guten Morgen "}`
	status := func() (enabled, available bool) {
		t.Helper()
		var reply struct{ Enabled, Available bool }
		if err := json.Unmarshal(call("POST", view+"/bridge", `{"method":"tts.status"}`, paired, 200).Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply.Enabled, reply.Available
	}

	call("POST", speech, hello, paired, 503) // no voice yet
	if _, available := status(); available {
		t.Fatal("speech offered without a voice")
	}
	installTestVoice(t, db, "voice-de", "de")
	enableTTSDirectly(t, api, db, "de", "voice-de")
	if enabled, available := status(); !enabled || !available {
		t.Fatal("the app cannot see that speech is ready")
	}

	spoken := call("POST", speech, hello, paired, 200)
	if got := spoken.Body.String(); !strings.HasPrefix(got, "wav:") || !strings.Contains(got, "Guten Morgen") {
		t.Fatalf("unexpected speech: %q", got)
	}
	if spoken.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("spoken text may stay in the browser cache: ", spoken.Header())
	}
	for body, want := range map[string]int{
		`{"text":"  "}`: 400, `{"text":"a\u0000b"}`: 400, `{}`: 400, `no`: 400, `{"text":"a","path":"x"}`: 400,
		`{"text":"` + strings.Repeat("ä", 601) + `"}`: 400, `{"text":"` + strings.Repeat("a", 9000) + `"}`: 400,
	} {
		call("POST", speech, body, paired, want)
	}
	call("POST", speech, hello, nil, 403)
	if w := send("POST", speech, hello, "https://foreign.example", paired); w.Code != 403 {
		t.Fatal("foreign page: ", w.Code)
	}
	call("POST", pluginSharePath("community.other")+"/speech", hello, paired, 403)
	for _, method := range []string{"tts.speak", "tts.stop", "tts.wait", "tts.prepare", "audio.clip"} { // never on the box
		call("POST", view+"/bridge", `{"method":"`+method+`","payload":{"text":"a"}}`, paired, 403)
	}
	offered := func() map[string]bool {
		t.Helper()
		var caps struct {
			Methods []struct {
				Method    string
				Available bool
			}
		}
		if err := json.Unmarshal(call("POST", view+"/bridge", `{"method":"host.capabilities"}`, paired, 200).Body.Bytes(), &caps); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, m := range caps.Methods {
			out[m.Method] = m.Available
		}
		return out
	}
	if got := offered(); !got["tts.speak"] || !got["tts.status"] || !got["tts.stop"] || !got["tts.wait"] ||
		got["tts.prepare"] || got["audio.note"] || got["audio.recording.play"] {
		t.Fatal("wrong capabilities for a paired browser: ", got)
	}

	// The permission can be taken back while the page is open.
	if _, err := manager.AppPermissionGrantsSet(app.ID, "audio", false); err != nil {
		t.Fatal(err)
	}
	call("POST", speech, hello, paired, 403)
	call("POST", view+"/bridge", `{"method":"tts.status"}`, paired, 403)
	if offered()["tts.speak"] {
		t.Fatal("speech offered without the permission")
	}
	if _, err := manager.AppPermissionGrantsSet(app.ID, "audio", true); err != nil {
		t.Fatal(err)
	}

	// Pages turned quickly: the text being spoken cannot be taken back, but
	// those behind it never reach the voice.
	engine.hold.Store(true)
	gone, leave := context.WithCancel(context.Background())
	left := make(chan struct{}, 3)
	turn := func(text string) {
		req := httptest.NewRequest("POST", origin+speech, strings.NewReader(`{"text":"`+text+`"}`)).WithContext(gone)
		req.RemoteAddr = "192.0.2.10:40000"
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(paired)
		h.ServeHTTP(httptest.NewRecorder(), req)
		left <- struct{}{}
	}
	go turn("Seite eins")
	<-engine.started
	go turn("Seite zwei")
	go turn("Seite drei")
	leave()
	for range 3 {
		<-left
	}
	engine.release <- struct{}{}
	go func() { engine.release <- struct{}{} }()
	call("POST", speech, `{"text":"Seite vier"}`, paired, 200)
	if text := <-engine.started; !strings.Contains(text, "vier") {
		t.Fatal("the voice still worked on a page nobody waits for: ", text)
	}

	// Revoked while the voice is still working: the finished file stays here.
	late := make(chan int)
	go func() { late <- send("POST", speech, `{"text":"Zu spät"}`, origin, paired).Code }()
	<-engine.started
	call("DELETE", adminRoute, "", admin, 204)
	engine.release <- struct{}{}
	if code := <-late; code != 403 {
		t.Fatal("speech after the pairing was revoked: ", code)
	}
	engine.hold.Store(false)
	call("POST", speech, hello, paired, 403)

	// A page cannot order speech without limit, and another browser is not affected.
	first, second := pair(), pair()
	for range sharedSpeechPerMinute {
		call("POST", speech, hello, first, 200)
	}
	call("POST", speech, hello, first, 429)
	call("POST", speech, hello, second, 200)
}
