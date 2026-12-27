package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
	"mupibox/internal/tidalapp"
)

// tidalRig is a box with an app for TIDAL, a simulated service on its socket
// and a simulated system agent. No test talks to TIDAL.
type tidalRig struct {
	*testing.T
	a       *API
	h       http.Handler
	manager *pluginapps.Manager
	cookie  *http.Cookie

	mu     sync.Mutex
	status tidalapp.Status
	orders []string
	calls  []string
	signed bool
	stream func(w http.ResponseWriter)
}

func (rig *tidalRig) agent(_ context.Context, order string) (tidalapp.Status, error) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	if order != "status" {
		rig.orders = append(rig.orders, order)
	}
	switch order {
	case "install":
		rig.status.Busy = true
	case "start":
		rig.status.Running = true
	case "stop":
		rig.status.Running = false
	case "purge":
		rig.status = tidalapp.Status{}
	}
	return rig.status, nil
}

func (rig *tidalRig) service(w http.ResponseWriter, r *http.Request) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.calls = append(rig.calls, r.Method+" "+r.URL.RequestURI())
	reply := func(code int, v any) { jsonResponse(w, code, v) }
	album := map[string]any{"id": "11", "type": "album", "name": "Synthetic album", "artist": "Nobody", "cover": "https://resources.tidal.com/images/a/320x320.jpg"}
	switch path := r.URL.Path; {
	case path == "/status" || path == "/logout" || path == "/login/cancel":
		if path == "/logout" {
			rig.signed = false
		}
		reply(200, map[string]any{"authenticated": rig.signed})
	case path == "/login/start":
		reply(200, map[string]any{"code": "ABCDE", "url": "https://link.tidal.com/ABCDE", "remaining_seconds": 300})
	case !rig.signed:
		reply(401, map[string]any{"error": "TIDAL account is not linked"})
	case path == "/item":
		reply(200, album)
	case path == "/tracks":
		reply(200, map[string]any{"complete": true, "items": []any{
			map[string]any{"id": "101", "type": "track", "name": "One"}, map[string]any{"id": "102", "type": "track", "name": "Two"}}})
	case path == "/search":
		reply(200, map[string]any{"albums": []any{album}, "artists": []any{map[string]any{"id": "x/y", "type": "artist", "name": "Invalid"}}})
	case strings.HasPrefix(path, "/stream/") && rig.stream != nil:
		rig.stream(w)
	case strings.HasPrefix(path, "/stream/"):
		reply(200, map[string]any{"url": "https://audio.tidal.com/" + strings.TrimPrefix(path, "/stream/")})
	default:
		reply(404, map[string]any{"error": "unknown"})
	}
}

func newTIDALRig(t *testing.T) *tidalRig {
	t.Helper()
	retry := tidalRetry
	tidalRetry = 5 * time.Millisecond
	t.Cleanup(func() { tidalRetry = retry })
	player, err := core.New(&library.Library{}, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	rig := &tidalRig{T: t, signed: true, status: tidalapp.Status{Installed: true}}
	rig.a = &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), Player: player}
	socket := filepath.Join(t.TempDir(), "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: http.HandlerFunc(rig.service)}}
	server.Start()
	t.Cleanup(server.Close)
	rig.a.tidalApp.socket, rig.a.tidalApp.agent = socket, rig.agent
	rig.manager = useIntegration(t, rig.a, "tidal")
	t.Cleanup(rig.a.Shutdown)
	rig.h = rig.a.Handler()
	rig.cookie = adminSessionForTest(t, rig.h)
	if err := rig.a.Store.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{
		{ID: "one", Labels: map[string]string{"de": "Kachel"}, Provider: "tidal", SourceType: "album", SourceRef: "11"}}}}}); err != nil {
		t.Fatal(err)
	}
	return rig
}

func (rig *tidalRig) do(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	rig.Helper()
	r := httptest.NewRequest(method, "http://box.test"+path, strings.NewReader(body))
	r.Header.Set("Origin", "http://box.test")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, r)
	return w
}

func (rig *tidalRig) agree() {
	rig.Helper()
	if w := rig.do("POST", "/api/admin/tidal/app/install", `{"consent":"tidal-unofficial-v2"}`, rig.cookie); w.Code != 200 {
		rig.Fatal(w.Code, w.Body)
	}
	rig.mu.Lock()
	rig.status.Busy, rig.status.Installed = false, true
	rig.mu.Unlock()
	rig.until("service started", func() bool { rig.mu.Lock(); defer rig.mu.Unlock(); return rig.status.Running })
}

func (rig *tidalRig) until(what string, done func() bool) {
	rig.Helper()
	for i := 0; i < 600; i++ {
		if done() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	rig.Fatal("waited in vain:", what)
}

func (rig *tidalRig) bridge(method, payload string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	rig.a.tidalAppBridge(w, httptest.NewRequest("POST", "/", nil), method, json.RawMessage(payload))
	return w
}

func TestTIDALNeedsAppAgreementAndPassword(t *testing.T) {
	rig := newTIDALRig(t)
	for _, route := range []string{"GET ", "POST /install", "POST /login", "POST /logout", "GET /search?q=abc"} {
		method, path, _ := strings.Cut(route, " ")
		if w := rig.do(method, "/api/admin/tidal/app"+path, "", nil); w.Code != 401 {
			t.Errorf("%s without a login: %d", route, w.Code)
		}
	}
	if w := rig.do("POST", "/api/admin/tidal/app/install", `{"consent":"yes"}`, rig.cookie); w.Code != 400 {
		t.Fatal("installed without the agreement", w.Code)
	}
	if rig.a.tidalPlayerReady() || len(rig.a.tidalHomeItemsForRow(HomeRowConfig{ID: "one", SourceType: "album", SourceRef: "11"})) != 0 {
		t.Fatal("active without the agreement")
	}
	if rig.mu.Lock(); len(rig.orders) != 0 || len(rig.calls) != 0 {
		t.Fatal(rig.orders, rig.calls)
	}
	rig.mu.Unlock()
	rig.agree()
	rig.until("ready", rig.a.tidalPlayerReady)
	if items := rig.a.tidalHomeItemsForRow(HomeRowConfig{ID: "one", SourceType: "album", SourceRef: "11"}); len(items) != 1 || items[0].Requires != requiresTIDAL {
		t.Fatal(items)
	}
	if w := rig.do("POST", "/api/admin/tidal/app/login", "", rig.cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "ABCDE") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestTIDALPlaysThroughAKeyedAddress(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	if err := rig.a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Provider: "tidal", Type: "track", ID: "102", ContextURI: "album:11"}); err != nil {
		t.Fatal(err)
	}
	now := rig.a.Player.Status()
	if len(now.Queue) != 2 || now.Index != 1 || now.Folder != "Synthetic album" || now.Queue[1].Provider != "tidal" {
		t.Fatalf("%+v", now)
	}
	path := strings.TrimPrefix(now.Queue[1].Path, "http://127.0.0.1:8090")
	get := func(path, from string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8090"+path, nil)
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		rig.h.ServeHTTP(w, r)
		return w
	}
	if w := get(path, "127.0.0.1:1"); w.Code != 307 || w.Header().Get("Location") != "https://audio.tidal.com/102" {
		t.Fatal(w.Code, w.Header())
	}
	if w := get(path, "192.168.1.9:1"); w.Code != 403 {
		t.Fatal("open to the network", w.Code)
	}
	if w := get("/api/tidal/stream/wrong/102", "127.0.0.1:1"); w.Code != 403 {
		t.Fatal("open without the key", w.Code)
	}
	rig.mu.Lock()
	rig.stream = func(w http.ResponseWriter) {
		jsonResponse(w, 200, map[string]any{"url": "https://tidal.com.attacker.test/x"})
	}
	rig.mu.Unlock()
	if w := get(path, "127.0.0.1:1"); w.Code != 502 || w.Header().Get("Location") != "" {
		t.Fatal("foreign address passed on", w.Code)
	}
	// Removing the app ends the title and the service.
	if err := rig.manager.SetEnabled("community.tidal", false); err != nil {
		t.Fatal(err)
	}
	rig.a.integrationsChanged()
	if state := rig.a.Player.Status().State; state != "stopped" {
		t.Fatal(state)
	}
	rig.until("service stopped", func() bool { rig.mu.Lock(); defer rig.mu.Unlock(); return !rig.status.Running })
	if err := rig.a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Provider: "tidal", Type: "album", ID: "11"}); err == nil {
		t.Fatal("played without the app")
	}
}

// With an ended subscription TIDAL refuses titles, not the account.
func TestTIDALRefusedTitleKeepsWhatPlays(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	if err := rig.a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Provider: "tidal", Type: "album", ID: "11"}); err != nil {
		t.Fatal(err)
	}
	session := rig.a.Player.Status().PlaybackSession
	rig.mu.Lock()
	rig.stream = func(w http.ResponseWriter) {
		jsonResponse(w, 403, map[string]any{"error": "TIDAL does not play this title for the account"})
	}
	rig.mu.Unlock()
	err := rig.a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Provider: "tidal", Type: "track", ID: "102", ContextURI: "album:11"})
	if err == nil || !strings.Contains(err.Error(), "does not play this title") {
		t.Fatal(err)
	}
	if now := rig.a.Player.Status(); now.PlaybackSession != session || now.State == "stopped" {
		t.Fatal("the running title ended")
	}
	if !rig.a.checkTIDALReady(t.Context()) {
		t.Fatal("signed out")
	}
}

func TestTIDALAppOpensOnlyWhatParentsChose(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	if w := rig.bridge("tidal.play", `{"type":"track","id":"102","parent":"album:11"}`); w.Code != 403 {
		t.Fatal("played before it was shown", w.Code)
	}
	if w := rig.bridge("tidal.tiles", `{}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"11"`) {
		t.Fatal(w.Code, w.Body)
	}
	for _, payload := range []string{`{"type":"album","id":"12"}`, `{"type":"library","id":"mine"}`, `{"type":"album","id":"11","parent":"album:99"}`} {
		if w := rig.bridge("tidal.play", payload); w.Code != 403 {
			t.Errorf("%s: %d", payload, w.Code)
		}
	}
	if w := rig.bridge("tidal.browse", `{"type":"album","id":"11"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "Two") {
		t.Fatal(w.Code, w.Body)
	}
	if w := rig.bridge("tidal.play", `{"type":"track","id":"102","parent":"album:11"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	rig.mu.Lock()
	rig.signed = false
	rig.mu.Unlock()
	if w := rig.bridge("tidal.browse", `{"type":"album","id":"11"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "tidal:setup") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestTIDALParentalBlock(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	settings, _, err := rig.a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if rig.a.tidalOverMusicAssistantBlocked("tidal://album/1") {
		t.Fatal("blocked without a block")
	}
	settings.ParentalControl.Enabled, settings.ParentalControl.BlockedProviders = true, []string{"tidal"}
	if err := rig.a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	for _, target := range []PlaybackTarget{{Provider: "tidal", Type: "album", ID: "11"},
		{Provider: "music-assistant", Type: "album", URI: "tidal--main://album/1"},
		{Provider: "music-assistant", Type: "track", URI: "library://track/1", ContextURI: "tidal://album/1"}} {
		if err := rig.a.ExecutePlaybackTarget(t.Context(), target); err == nil || !strings.Contains(err.Error(), "tidal is blocked") {
			t.Errorf("%+v: %v", target, err)
		}
	}
	if w := rig.bridge("tidal.tiles", `{}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, category := range rig.a.Home().Categories {
		for _, row := range category.Rows {
			if len(row.Items) > 0 && row.Items[0].Provider == "tidal" {
				t.Fatal("blocked tile shown")
			}
		}
	}
}

func TestTIDALForgetRemovesAgreementAndSignIn(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	remove := func() int { return rig.do("DELETE", "/api/admin/integrations/tidal", "", rig.cookie).Code }
	if code := remove(); code != 409 {
		t.Fatal("removed while the app is installed", code)
	}
	if err := rig.manager.Remove("community.tidal"); err != nil {
		t.Fatal(err)
	}
	rig.a.integrationsChanged()
	if !rig.a.integrationStored("tidal") {
		t.Fatal("the agreement is gone with the app")
	}
	rig.until("removed", func() bool { return remove() == 200 })
	rig.mu.Lock()
	orders := slices.Clone(rig.orders)
	rig.mu.Unlock()
	if !slices.Contains(orders, "purge") || rig.a.integrationStored("tidal") {
		t.Fatal(orders)
	}
	nav, err := rig.a.Store.LoadNavigation()
	if err != nil || len(nav.Categories) != 1 || len(nav.Categories[0].Rows) != 1 {
		t.Fatal("tiles were deleted", err, nav)
	}
}

func TestTIDALSearchDropsInvalidResults(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	w := rig.do("GET", "/api/admin/tidal/app/search?q=abc", "", rig.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Synthetic album") || strings.Contains(w.Body.String(), "Invalid") {
		t.Fatal(w.Code, w.Body)
	}
	// Children find nothing in TIDAL until parents approve the catalogue.
	rig.until("ready", rig.a.tidalPlayerReady)
	approved, err := rig.a.approvedMediaCatalogs()
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range approved {
		if catalog.ID == "tidal" {
			t.Fatal("searchable without approval")
		}
	}
}

// What was shown to one child, or for a tile that is gone, stays closed.
func TestTIDALAppForgetsAfterAProfileOrTileChange(t *testing.T) {
	rig := newTIDALRig(t)
	rig.agree()
	open := func() int { return rig.bridge("tidal.play", `{"type":"track","id":"102","parent":"album:11"}`).Code }
	show := func() {
		t.Helper()
		if w := rig.bridge("tidal.tiles", `{}`); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		if w := rig.bridge("tidal.browse", `{"type":"album","id":"11"}`); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	show()
	if code := open(); code != 200 {
		t.Fatal(code)
	}
	rig.a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Profiles = map[string]store.ParentalProfile{"kid": {Name: "Kid"}}
		r.ActiveProfile = "kid"
	})
	if code := open(); code != 403 {
		t.Fatal("open for another profile:", code)
	}
	show()
	if code := open(); code != 200 {
		t.Fatal(code)
	}
	nav, err := rig.a.Store.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows = nil
	if err := rig.a.Store.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if code := open(); code != 403 {
		t.Fatal("open without its tile:", code)
	}
	if w := rig.bridge("tidal.cover", `{"type":"album","id":"11"}`); w.Code != 403 {
		t.Fatal("cover without its tile:", w.Code)
	}
}

func TestTIDALTileLimit(t *testing.T) {
	for _, kind := range []string{"album", "playlist"} {
		rig := newTIDALRig(t)
		rig.agree()
		settings, _, err := rig.a.Store.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.ParentalControl.Enabled = true
		if err := rig.a.Store.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		if err := rig.a.Store.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{
			{ID: "one", Labels: map[string]string{"de": "Kachel"}, Provider: "tidal", SourceType: kind, SourceRef: "11"}}}}}); err != nil {
			t.Fatal(err)
		}
		// The limit parents can choose is the one that is counted.
		id, now := tileQuotaKey("tidal-context", "11"), time.Now()
		if _, offered := rig.a.availableTileBudgets()[id]; !offered {
			t.Fatal(kind, "has no limit to choose")
		}
		rig.a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
			r.Tiles[id] = store.TileBudget{Kind: "tidal-context", Ref: "11", Title: "Tile", Minutes: 1, Day: parentalDayKey(now), Used: 58}
		})
		rig.bridge("tidal.tiles", `{}`)
		rig.bridge("tidal.browse", `{"type":"`+kind+`","id":"11"}`)
		target := PlaybackTarget{Provider: "tidal", Type: "track", ID: "102", ContextURI: kind + ":11"}
		if err := rig.a.ExecutePlaybackTarget(t.Context(), target); err != nil {
			t.Fatal(err)
		}
		rig.a.accountAndEnforceTiles(t.Context(), now, 2)
		if state := rig.a.Player.Status().State; state != "paused" {
			t.Fatal(kind, "limit not counted:", state)
		}
		for _, target := range []PlaybackTarget{target, {Provider: "tidal", Type: kind, ID: "11"}} {
			if err := rig.a.ExecutePlaybackTarget(t.Context(), target); !errors.Is(err, errTileLimit) {
				t.Fatal(kind, err)
			}
		}
		if w := rig.bridge("tidal.play", `{"type":"track","id":"102","parent":"`+kind+`:11"}`); w.Code != 403 || !strings.Contains(w.Body.String(), "tidal:locked") {
			t.Fatal(kind, w.Code, w.Body)
		}
	}
}

// Its setup page works only with the app switched on; nothing runs before the
// parents agree.
func TestTIDALAppStartsSwitchedOnButIdle(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	manifest := integrationManifest("community.tidal", "tidal")
	manifest.Integrations = []pluginapps.Integration{{Point: "provider", Use: "tidal"}}
	if a.pluginInstallOptions().StartDisabled(manifest) {
		t.Fatal("the app starts switched off and cannot be set up")
	}
	a.syncTIDALApp()
	if a.tidalWanted() {
		t.Fatal("wanted without the agreement")
	}
}

type coverHost struct{ asked []string }

func (c *coverHost) RoundTrip(r *http.Request) (*http.Response, error) {
	c.asked = append(c.asked, r.URL.String())
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.WriteString("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa7\x35\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82")
	return w.Result(), nil
}

// The app and the tile get the picture from the box, fetched once.
func TestTIDALCoversComeFromTheBox(t *testing.T) {
	rig := newTIDALRig(t)
	host := &coverHost{}
	rig.a.ArtworkCache = artwork.New(t.TempDir())
	rig.a.ArtworkCache.Client = &http.Client{Transport: host}
	rig.agree()
	if w := rig.bridge("tidal.tiles", `{}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	w := rig.bridge("tidal.cover", `{"type":"album","id":"11"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "data:image/png;base64,") {
		t.Fatal(w.Code, w.Body)
	}
	items := rig.a.tidalHomeItemsForRow(HomeRowConfig{ID: "one", Provider: "tidal", SourceType: "album", SourceRef: "11"})
	if len(items) != 1 || !strings.HasPrefix(items[0].Cover, "/api/artwork/") {
		t.Fatalf("tile without its cover: %+v", items)
	}
	if got := rig.do("GET", items[0].Cover, "", nil); got.Code != 200 || got.Header().Get("Content-Type") != "image/png" {
		t.Fatal(got.Code, got.Header())
	}
	if !slices.Equal(host.asked, []string{"https://resources.tidal.com/images/a/320x320.jpg"}) {
		t.Fatal(host.asked)
	}
}
