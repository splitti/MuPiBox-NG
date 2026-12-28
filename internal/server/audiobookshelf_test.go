package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/audiobookshelf"
	"mupibox/internal/store"
)

type fakeABS struct {
	mu      sync.Mutex
	remote  audiobookshelf.Progress
	patches []audiobookshelf.Progress
	down    bool
	denied  bool
}

func (f *fakeABS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.denied {
		w.WriteHeader(401)
		return
	}
	book := func(id, lib string) string {
		return `{"id":"` + id + `","libraryId":"` + lib + `","mediaType":"book","media":{"metadata":{"title":"T ` + id + `"},"audioFiles":[` +
			`{"ino":"1","index":1,"duration":100,"metadata":{"ext":".mp3"}},{"ino":"2","index":2,"duration":200,"metadata":{"ext":".mp3"}}]}}`
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/me/progress/") && f.down:
		w.WriteHeader(503)
	case strings.HasPrefix(r.URL.Path, "/api/me/progress/") && r.Method == http.MethodPatch:
		var p audiobookshelf.Progress
		_ = json.NewDecoder(r.Body).Decode(&p)
		f.patches = append(f.patches, p)
		f.remote = p
	case strings.HasPrefix(r.URL.Path, "/api/me/progress/"):
		if f.remote.Duration == 0 {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(f.remote)
	case r.URL.Path == "/api/libraries/lib/search":
		_, _ = io.WriteString(w, `{"book":[{"libraryItem":`+book("b1", "lib")+`},{"libraryItem":`+book("other", "private")+`},{"libraryItem":{"id":"ebook","libraryId":"lib","mediaType":"book","media":{"metadata":{"title":"E"},"audioFiles":[]}}}],"authors":[]}`)
	case r.URL.Path == "/api/items/b1":
		_, _ = io.WriteString(w, book("b1", "lib"))
	case r.URL.Path == "/api/items/other":
		_, _ = io.WriteString(w, book("other", "private"))
	case r.URL.Path == "/api/items/b1/file/2":
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		_, _ = io.WriteString(w, "data")
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeABS) uploads() []audiobookshelf.Progress {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]audiobookshelf.Progress(nil), f.patches...)
}

func absTestAPI(t *testing.T, sync bool) (*API, *fakeABS, *clockBackend) {
	t.Helper()
	allowed, tick, save := audiobookshelf.AddressAllowed, absTick, absSaveEvery
	absSaveEvery = 0
	audiobookshelf.AddressAllowed = func(netip.Addr, bool) bool { return true }
	absTick = 20 * time.Millisecond
	fake := &fakeABS{}
	srv := httptest.NewServer(fake)
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	backend := &clockBackend{duration: 200}
	player, err := core.New(&library.Library{}, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAudiobookshelf(store.AudiobookshelfConfig{ServerURL: srv.URL, AllowPrivateHTTP: true, Libraries: []string{"lib"}, Sync: sync}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAudiobookshelfToken("tok"); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Player: player}
	useIntegration(t, a, "audiobookshelf")
	t.Cleanup(func() {
		a.Shutdown()
		srv.Close()
		audiobookshelf.AddressAllowed, absTick, absSaveEvery = allowed, tick, save
	})
	return a, fake, backend
}

func absPosition(t *testing.T, a *API, profile string) store.AudiobookPosition {
	t.Helper()
	all, err := a.Store.AudiobookPositions(profile)
	if err != nil {
		t.Fatal(err)
	}
	return all["b1"]
}

// Listening into the second file, stopping and starting again continues there,
// counted over the whole book in both directions.
func TestAudiobookResumeAcrossFilesAndSync(t *testing.T) {
	a, fake, backend := absTestAPI(t, true)
	fake.remote = audiobookshelf.Progress{CurrentTime: 130, Duration: 300, LastUpdate: 5}
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal(err)
	}
	status := func() core.Status { a.Player.Tick(); return a.Player.Status() }
	waitFor(t, "second file at 30 s", 3*time.Second, func() bool {
		s := status()
		return s.Index == 1 && s.Position == 30
	})
	backend.play(15)
	waitFor(t, "saved position", 3*time.Second, func() bool { status(); return absPosition(t, a, "").Current == 145 })
	if err := a.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "upload", 3*time.Second, func() bool {
		p := fake.uploads()
		return len(p) > 0 && p[len(p)-1].CurrentTime == 145 && p[len(p)-1].Duration == 300
	})
	waitFor(t, "not pending", 3*time.Second, func() bool { return !absPosition(t, a, "").Pending })
	if err := a.absPlay(context.Background(), "b1", true); err != nil {
		t.Fatal(err)
	}
	if s := a.Player.Status(); s.Index != 0 {
		t.Fatal("restart must begin at the first file", s.Index)
	}
}

func TestAudiobookOfflineAndProfiles(t *testing.T) {
	a, fake, backend := absTestAPI(t, true)
	fake.down = true
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal("an unreachable progress service must not stop playback:", err)
	}
	waitFor(t, "loaded", 3*time.Second, func() bool { a.Player.Tick(); return a.Player.Status().State == "playing" })
	backend.play(40)
	waitFor(t, "kept locally", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current == 40 })
	_ = a.Player.Execute(core.Command{Action: "stop"})
	waitFor(t, "pending", 3*time.Second, func() bool { return absPosition(t, a, "").Pending })
	time.Sleep(60 * time.Millisecond)
	fake.mu.Lock()
	fake.down = false
	fake.mu.Unlock()
	a.absFlush(context.Background(), "")
	if p := fake.uploads(); len(p) != 1 || p[0].CurrentTime != 40 || absPosition(t, a, "").Pending {
		t.Fatal("waiting position was not sent", p)
	}
	// Another profile neither sees the position nor uses the account.
	if err := a.Store.SaveParentalRuntime(store.ParentalRuntimeState{ActiveProfile: "kid"}); err != nil {
		t.Fatal(err)
	}
	if absPosition(t, a, "kid").Current != 0 || a.absSyncs("kid") {
		t.Fatal("profiles share data")
	}
}

func TestAudiobookAccessRules(t *testing.T) {
	a, fake, _ := absTestAPI(t, false)
	if err := a.absPlay(context.Background(), "other", false); err == nil {
		t.Fatal("a book of an unapproved library played")
	}
	get := func(path, remote string, header string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = remote
		if header != "" {
			r.Header.Set("X-Forwarded-For", header)
		}
		w := httptest.NewRecorder()
		mux := http.NewServeMux()
		a.registerAudiobookshelf(mux)
		mux.ServeHTTP(w, r)
		return w
	}
	stream := "/api/audiobookshelf/stream/" + a.absStreamKey() + "/"
	if w := get(stream+"b1/2", "127.0.0.1:1", ""); w.Code != 206 || w.Body.String() != "data" {
		t.Fatal(w.Code, w.Body.String())
	}
	// Through the web port a stranger looks local: only the key keeps them out.
	if get("/api/audiobookshelf/stream/guess/b1/2", "127.0.0.1:1", "").Code != 403 || get(stream+"b1/2", "192.168.1.9:1", "").Code != 403 {
		t.Fatal("stream reachable from the network")
	}
	if get(stream+"b1/77", "127.0.0.1:1", "").Code != 404 || get(stream+"other/1", "127.0.0.1:1", "").Code == 200 {
		t.Fatal("foreign file served")
	}
	fake.mu.Lock()
	fake.denied = true
	fake.mu.Unlock()
	w := httptest.NewRecorder()
	a.audiobookshelfBridge(w, httptest.NewRequest(http.MethodPost, "/", nil), "audiobookshelf.books", nil)
	if !strings.Contains(w.Body.String(), `"error":"audiobookshelf:token"`) {
		t.Fatal(w.Code, w.Body.String())
	}
}

// A saved token must never be sent to a newly entered address.
func TestAudiobookTokenStaysWithItsServer(t *testing.T) {
	a, _, _ := absTestAPI(t, false)
	a.abs.positions.Lock()
	_ = a.Store.SaveAudiobookPosition("", "b1", store.AudiobookPosition{Current: 3})
	a.abs.positions.Unlock()
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	body := `{"server_url":"http://127.0.0.1:9","allow_private_http":true,"libraries":["lib"]}`
	r := httptest.NewRequest(http.MethodPut, "/api/admin/audiobookshelf/config", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	a.registerAudiobookshelf(mux)
	mux.ServeHTTP(w, r)
	token, _ := a.Store.LoadAudiobookshelfToken()
	if w.Code != 200 || token != "" || absPosition(t, a, "").Current != 3 || strings.Contains(w.Body.String(), "tok\"") {
		t.Fatal(w.Code, token, w.Body.String())
	}
}

// Stop and play go on where the book was; previous and the next file do not
// jump there.
func TestAudiobookStopThenPlay(t *testing.T) {
	a, _, backend := absTestAPI(t, false)
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal(err)
	}
	command := func(action string) {
		t.Helper()
		if err := a.Player.Execute(core.Command{Action: action}); err != nil {
			t.Fatal(action, err)
		}
	}
	at := func(what string, index int, position float64) {
		t.Helper()
		waitFor(t, what, 3*time.Second, func() bool {
			a.Player.Tick()
			s := a.Player.Status()
			return s.State == "playing" && s.Index == index && s.Position == position
		})
	}
	at("start", 0, 0)
	backend.play(40)
	waitFor(t, "saved", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current == 40 })
	command("stop")
	time.Sleep(60 * time.Millisecond)
	command("play")
	at("resumed", 0, 40)
	// The watcher is still there after the stop.
	backend.play(5)
	waitFor(t, "saved after stop and play", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current == 45 })
	command("next")
	at("next file", 1, 0)
	backend.play(10)
	waitFor(t, "saved in file two", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current == 110 })
	command("previous")
	at("previous file from its start", 0, 0)
}

// A position that was only looked at never replaces the server's.
func TestAudiobookOldPositionIsNotUploaded(t *testing.T) {
	a, fake, _ := absTestAPI(t, true)
	a.abs.positions.Lock()
	_ = a.Store.SaveAudiobookPosition("", "b1", store.AudiobookPosition{Current: 10, At: 5, Library: "lib"})
	a.abs.positions.Unlock()
	fake.down = true
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal(err)
	}
	_ = a.Player.Execute(core.Command{Action: "stop"})
	time.Sleep(100 * time.Millisecond)
	if p := absPosition(t, a, ""); p.At != 5 || p.Pending {
		t.Fatal("unchanged position marked as new", p)
	}
}

func TestAudiobookDeletedProfile(t *testing.T) {
	a, _, _ := absTestAPI(t, false)
	id := "0123456789abcdef0123456789abcdef"
	cfg, _ := a.Store.LoadAudiobookshelf()
	cfg.Sync, cfg.SyncProfile = true, id
	if err := a.Store.SaveAudiobookshelf(cfg); err != nil {
		t.Fatal(err)
	}
	a.abs.positions.Lock()
	_ = a.Store.SaveAudiobookPosition(id, "b1", store.AudiobookPosition{Current: 3})
	a.abs.positions.Unlock()
	if !store.ValidParentalProfileID(id) {
		t.Fatal("test id")
	}
	if err := a.Store.SaveProfilesAndLibraries(store.ParentalRuntimeState{}, store.ChildLibraries{}, id); err != nil {
		t.Fatal(err)
	}
	cfg, _ = a.Store.LoadAudiobookshelf()
	if p, _ := a.Store.AudiobookPositions(id); len(p) != 0 || cfg.Sync || cfg.SyncProfile != "" {
		t.Fatal("profile data left", p, cfg)
	}
}

// A box without a clock chip may be behind the server.
func TestAudiobookClockBehindServer(t *testing.T) {
	a, fake, backend := absTestAPI(t, true)
	ahead := time.Now().Add(time.Hour).UnixMilli()
	fake.remote = audiobookshelf.Progress{CurrentTime: 20, Duration: 300, LastUpdate: ahead}
	if err := a.absPlay(context.Background(), "b1", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "server position", 3*time.Second, func() bool { a.Player.Tick(); return a.Player.Status().Position == 20 })
	backend.play(10)
	waitFor(t, "saved", 3*time.Second, func() bool { a.Player.Tick(); return absPosition(t, a, "").Current == 30 })
	_ = a.Player.Execute(core.Command{Action: "stop"})
	waitFor(t, "uploaded", 3*time.Second, func() bool {
		p := fake.uploads()
		return len(p) > 0 && p[len(p)-1].CurrentTime == 30
	})
}

// The player must not wait for a connection that is being set up.
func TestAudiobookResumeNeedsNoNetworkLock(t *testing.T) {
	a := &API{}
	a.abs.mu.Lock()
	defer a.abs.mu.Unlock()
	done := make(chan int64, 1)
	go func() { done <- a.absResumeAt("abs:b1:1") }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked by the connection lock")
	}
}
