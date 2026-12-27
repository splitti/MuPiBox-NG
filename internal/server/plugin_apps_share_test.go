package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPluginWebShareAuthorization(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	app, err := manager.Install(examplePluginPayload(t, "[\"storage\"]"), []string{"storage"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:  store.DisplaySettings{Brightness: 90},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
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
	h := (&API{Store: db}).Handler()
	call := func(method, path, body, requestOrigin string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:40000"
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	adminRoute := "/api/admin/plugin-apps/" + app.ID + "/web-share"
	view := pluginSharePath(app.ID)
	call("POST", adminRoute, "", origin, nil, 401)
	call("GET", view, "", "", nil, 403)
	call("GET", view+"/join", "", "", nil, 200)
	admin := call("POST", "/api/admin/login", "{\"password\":\""+password+"\"}", origin, nil, 200).Result().Cookies()[0]
	call("POST", adminRoute, "", "https://foreign.example", admin, 403)

	first := call("POST", adminRoute, "", origin, admin, 200)
	var qr struct {
		URL string
		PNG []byte
	}
	if err := json.Unmarshal(first.Body.Bytes(), &qr); err != nil || len(qr.PNG) == 0 {
		t.Fatal("pairing response did not contain a QR image", err)
	}
	link, err := url.Parse(qr.URL)
	if err != nil || link.Scheme != "https" || link.Host != "mupibox.local" || link.Path != view+"/join" || link.RawQuery != "" || len(link.Fragment) != 64 {
		t.Fatal("pairing URL did not bind the invitation to the app path and fragment", err)
	}
	join := "{\"code\":\"" + link.Fragment + "\"}"
	call("POST", view+"/join", join, "https://foreign.example", nil, 403)
	paired := call("POST", view+"/join", join, origin, nil, 204).Result().Cookies()[0]
	if paired.Name != pluginShareCookieTLS || !paired.HttpOnly || !paired.Secure || paired.Path != view || paired.SameSite != http.SameSiteStrictMode || paired.Value == link.Fragment {
		t.Fatal("paired session cookie lacks required isolation")
	}
	call("POST", view+"/join", join, origin, nil, 403)
	page := call("GET", view, "", "", paired, 200)
	if !strings.Contains(page.Body.String(), `<button id="sound" type="button" hidden>Ton einschalten</button>`) ||
		!strings.Contains(page.Header().Get("Content-Security-Policy"), "media-src blob:") {
		t.Fatal("the paired page cannot play a recording")
	}
	if !strings.Contains(page.Body.String(), "data-shared=\"true\"") || !strings.Contains(page.Body.String(), "sandbox=\"allow-scripts\"") || strings.Contains(page.Body.String(), paired.Value) {
		t.Fatal("shared runner was not isolated from app code")
	}
	call("GET", pluginSharePath("community.other"), "", "", paired, 403)
	call("GET", "/plugin-apps/play?id="+app.ID, "", "", paired, 403)
	call("GET", "/api/admin/plugin-apps", "", "", paired, 401)
	call("POST", adminRoute, "", origin, paired, 401)
	pairBridge := view + "/bridge"
	if status := call("POST", pairBridge, "{\"method\":\"app.status\"}", origin, paired, 200); !strings.Contains(status.Body.String(), "\"running\":false") {
		t.Fatal("paired browser gets no app status", status.Body.String())
	}
	call("POST", pairBridge, "{\"method\":\"host.context\"}", origin, nil, 403)
	call("POST", pairBridge, "{\"method\":\"host.context\"}", "https://foreign.example", paired, 403)
	call("POST", pairBridge, "{\"method\":\"device.system\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"homeassistant.command\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"wled.command\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"audiobookshelf.play\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"shared.list\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"storage.set\",\"payload\":{\"key\":\"progress\",\"value\":4}}", origin, paired, 200)
	stored := call("POST", pairBridge, "{\"method\":\"storage.get\",\"payload\":{\"key\":\"progress\"}}", origin, paired, 200)
	if !strings.Contains(stored.Body.String(), "\"value\":4") {
		t.Fatal("app storage did not survive the round trip")
	}
	call("POST", adminRoute, `{"includeSharedAssets":true}`, origin, admin, 403)
	books, err := manager.Install(photoFixturePackage(t, "community.buecherkiste", []string{"shared-assets"}), []string{"shared-assets"})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", root)
	dir := filepath.Join(root, books.ID, "books")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.json"), []byte(`{"title":"Synthetic"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, books.ID, "private.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	bookAdmin := "/api/admin/plugin-apps/" + books.ID + "/web-share"
	bookView := pluginSharePath(books.ID)
	pairBook := func(opt string) *http.Cookie {
		t.Helper()
		resp := call("POST", bookAdmin, opt, origin, admin, 200)
		var q struct{ URL string }
		if err := json.Unmarshal(resp.Body.Bytes(), &q); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(q.URL)
		if err != nil {
			t.Fatal(err)
		}
		return call("POST", bookView+"/join", `{"code":"`+u.Fragment+`"}`, origin, nil, 204).Result().Cookies()[0]
	}
	defaultPair := pairBook("")
	call("POST", bookView+"/bridge", `{"method":"shared.list"}`, origin, defaultPair, 403)
	bookPair := pairBook(`{"includeSharedAssets":true}`)
	listed := call("POST", bookView+"/bridge", `{"method":"shared.list","payload":{"path":"books"}}`, origin, bookPair, 200)
	if !strings.Contains(listed.Body.String(), "book.json") {
		t.Fatal("missing approved asset")
	}
	caps := call("POST", bookView+"/bridge", `{"method":"host.capabilities"}`, origin, bookPair, 200)
	var result struct {
		Methods []struct {
			Method    string
			Available bool
		}
	}
	if err := json.Unmarshal(caps.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for _, m := range result.Methods {
		if (m.Method == "shared.list" || m.Method == "shared.read") && !m.Available {
			t.Fatal("missing scoped file capability")
		}
		if m.Method == "camera.capture" && m.Available {
			t.Fatal("unrelated capability enabled")
		}
	}
	read := func(path string, cookie *http.Cookie, header bool, want int) {
		t.Helper()
		req := httptest.NewRequest("GET", origin+bookView+"/shared/"+path, nil)
		req.AddCookie(cookie)
		if header {
			req.Header.Set("X-MuPiBox-Shared-Read", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("shared read: got %d want %d: %s", w.Code, want, w.Body.String())
		}
		if want == 200 && (w.Header().Get("Content-Disposition") != "attachment" || !strings.Contains(w.Body.String(), "Synthetic")) {
			t.Fatal("unsafe or unexpected shared response")
		}
	}
	read("books/book.json", bookPair, true, 200)
	read("books/book.json", bookPair, false, 403)
	read("books/book.json", defaultPair, true, 403)
	read("private.json", bookPair, true, 404)
	read("books/book.json", paired, true, 403)
	call("DELETE", bookAdmin, "", origin, admin, 204)
	read("books/book.json", bookPair, true, 403)
	call("DELETE", adminRoute, "", origin, paired, 401)
	call("DELETE", adminRoute, "", origin, admin, 204)
	call("POST", pairBridge, "{\"method\":\"host.context\"}", origin, paired, 403)
}

func TestPluginWebShareGrantExpiryAndScope(t *testing.T) {
	shares := &pluginWebShares{grants: make(map[[32]byte]pluginShareGrant)}
	now := time.Now()
	invite := strings.Repeat("a", 64)
	session := strings.Repeat("b", 64)
	if !shares.addInvite("community.first", invite, now, "") {
		t.Fatal("failed to issue invite")
	}
	if redeemed(shares, "community.second", invite, session, now) ||
		redeemed(shares, "community.first", invite, session, now.Add(pluginShareInviteTTL)) {
		t.Fatal("different app or expired code was accepted")
	}
	if !redeemed(shares, "community.first", invite, session, now) ||
		redeemed(shares, "community.first", invite, session, now) {
		t.Fatal("code did not redeem exactly once")
	}
	if !shares.sessionValid("community.first", session, now) ||
		shares.sessionValid("community.second", session, now) ||
		shares.sessionValid("community.first", session, now.Add(pluginShareSessionTTL)) {
		t.Fatal("session scope or expiration was not enforced")
	}
	shares.closeSession("community.first", session)
	if shares.sessionValid("community.first", session, now) {
		t.Fatal("closed session was accepted")
	}
}

func TestPluginWebShareAssetsScope(t *testing.T) {
	shares := &pluginWebShares{grants: make(map[[32]byte]pluginShareGrant)}
	now := time.Now()
	invite, session := strings.Repeat("a", 64), strings.Repeat("b", 64)
	scope := `["books"]`
	if !shares.addInvite("community.first", invite, now, scope) || !redeemed(shares, "community.first", invite, session, now) {
		t.Fatal("pairing failed")
	}
	if len(shares.assetsAllowed("community.first", session, scope, now)) != 1 {
		t.Fatal("approved directory denied")
	}
	for _, bad := range []string{"", `["books","private"]`, `["private"]`} {
		if len(shares.assetsAllowed("community.first", session, bad, now)) != 0 {
			t.Fatal("changed directory scope accepted")
		}
	}
	if len(shares.assetsAllowed("community.first", session, scope, now.Add(pluginShareSessionTTL))) != 0 {
		t.Fatal("expired scope accepted")
	}
}

func redeemed(shares *pluginWebShares, id, invite, session string, now time.Time) bool {
	_, err := shares.redeem(id, invite, session, true, now)
	return err == nil
}
