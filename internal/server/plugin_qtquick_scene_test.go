package server

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestQtSceneTouchDiscoveryWithoutWebEngine(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	files := map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.native-demo","name":"Native","version":"0.1.0","runtime":"qtquick-scene","entry":"scene.json","permissions":[]}`,
		"scene.json":    `{"sceneVersion":1,"background":"#102539","elements":[{"type":"button","x":30,"y":30,"width":150,"height":70,"text":"Collect","action":"increment"}]}`,
	}
	for name, body := range files {
		f, e := archive.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(body)); e != nil {
			t.Fatal(e)
		}
	}
	if e := archive.Close(); e != nil {
		t.Fatal(e)
	}
	app, err := manager.Install(buffer.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}}))
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	request := func(route string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", route, nil)
		r.RemoteAddr = "127.0.0.1:5678"
		r.Host = "127.0.0.1:8090"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	list := request("/api/plugin-apps/touch/apps")
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"runtime":"qtquick-scene"`) {
		t.Fatalf("native runtime not advertised: %d %s", list.Code, list.Body.String())
	}
	scene := request("/api/plugin-apps/assets/" + app.ID + "/scene.json")
	if scene.Code != 200 || !strings.Contains(scene.Body.String(), `"sceneVersion":1`) {
		t.Fatalf("trusted JSON scene not served: %d %s", scene.Code, scene.Body.String())
	}
	touch := request("/plugin-apps/touch?id=" + app.ID)
	if touch.Code != 415 {
		t.Fatalf("native app incorrectly launched by WebEngine: %d %s", touch.Code, touch.Body.String())
	}
	// Native app bridge sessions must not leak via LAN access, form posts,
	// or browser-originated cross-site calls. They are scoped and revocable.
	postSession := func(remote, contentType, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/plugin-apps/touch/"+app.ID+"/native-session", strings.NewReader("{}"))
		r.RemoteAddr = remote
		r.Host = "127.0.0.1:8090"
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if r := postSession("192.168.249.44:9999", "application/json", ""); r.Code != 403 {
		t.Fatalf("LAN minted token: %d", r.Code)
	}
	if r := postSession("127.0.0.1:5678", "application/x-www-form-urlencoded", ""); r.Code != 403 {
		t.Fatalf("form minted token: %d", r.Code)
	}
	if r := postSession("127.0.0.1:5678", "application/json", "https://evil.example"); r.Code != 403 {
		t.Fatalf("browser origin minted token: %d", r.Code)
	}
	auth := postSession("127.0.0.1:5678", "application/json;charset=UTF-8", "")
	if auth.Code != 200 {
		t.Fatalf("native session failed: %d %s", auth.Code, auth.Body.String())
	}
	tokens := regexp.MustCompile(`"token":"([a-f0-9]{64})"`).FindStringSubmatch(auth.Body.String())
	if len(tokens) != 2 {
		t.Fatalf("missing scoped token: %s", auth.Body.String())
	}
	bridge := func(route, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", route, strings.NewReader(`{"method":"storage.get","payload":{"key":"qtquick-score"}}`))
		r.Host = "127.0.0.1:8090"
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("X-MuPiBox-Touch-Session", token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	bridgeURL := "/api/plugin-apps/touch/" + app.ID + "/bridge"
	if r := bridge(bridgeURL, ""); r.Code != 403 {
		t.Fatalf("unauthorized bridge: %d", r.Code)
	}
	if r := bridge(bridgeURL, tokens[1]); r.Code != 403 {
		t.Fatalf("storage without permission: %d", r.Code)
	}
	r := httptest.NewRequest("POST", "/api/plugin-apps/touch/"+app.ID+"/exit", nil)
	r.Host = "127.0.0.1:8090"
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("X-MuPiBox-Touch-Session", tokens[1])
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("native session revoke: %d", w.Code)
	}
	if r := bridge(bridgeURL, tokens[1]); r.Code != 403 {
		t.Fatalf("revoked token accepted: %d", r.Code)
	}
}

func TestPluginTouchSessionsRevokedWhenAppDisabled(t *testing.T) {
	s := touchTokenStore{tokens: map[string]pluginTouchSession{}}
	a, e := s.new("community.native-a")
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.new("community.native-b")
	if e != nil {
		t.Fatal(e)
	}
	if !s.valid("community.native-a", a) || !s.valid("community.native-b", b) {
		t.Fatal("missing initial sessions")
	}
	s.revokeApp("community.native-a")
	if s.valid("community.native-a", a) {
		t.Fatal("disabled app session still active")
	}
	if !s.valid("community.native-b", b) {
		t.Fatal("unrelated app session revoked")
	}
}

func TestRunnerClientLossReleasesOnlyItsOwnVoice(t *testing.T) {
	sessions := touchTokenStore{tokens: map[string]pluginTouchSession{}}
	const id = "community.mupi-run-native"
	token, err := sessions.new(id)
	if err != nil {
		t.Fatal(err)
	}
	owner := "touch:" + token
	player := &pianoStreamPlayer{running: true}
	if err := player.playPluginAudio(owner, []int16{10, 20}, 20, true); err != nil {
		t.Fatal(err)
	}
	other, err := sessions.new("community.demo")
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.revoke(other)
	testserver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessions.serveRunnerSession(r.Context(), w, token, []string{"audio"})
	}))
	defer testserver.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", testserver.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := testserver.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadBytes('\n')
	var opening struct{ Token string }
	if err != nil || json.Unmarshal(line, &opening) != nil || opening.Token != token || !sessions.valid(id, token) {
		t.Fatal("runner connection did not establish its session")
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		player.mu.Lock()
		stopped := player.pluginMusic == nil
		player.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("orphaned music kept playing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sessions.valid(id, token) || !sessions.valid("community.demo", other) {
		t.Fatal("incorrect session cleanup")
	}
}
