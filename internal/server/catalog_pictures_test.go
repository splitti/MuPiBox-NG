package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
	"mupibox/internal/themepacks"
)

var storeTestWebP = append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8 "), make([]byte, 32)...)

// fakeGitHub answers for both catalogs and counts the requests for pictures.
type fakeGitHub struct {
	mu    sync.Mutex
	files map[string][]byte
	down  bool
	asked map[string]int
}

func (g *fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/splitti/MuPiBox-NG-Plugins/main/")
	g.asked[path]++
	if g.down || r.URL.Hostname() != "raw.githubusercontent.com" {
		return nil, errors.New("offline")
	}
	if data, ok := g.files[path]; ok {
		return pluginCatalogResponse(200, data), nil
	}
	return pluginCatalogResponse(404, []byte("404")), nil
}

func pictureTestAPI(t *testing.T) (*fakeGitHub, *API, func(method, url, body string, login bool) *httptest.ResponseRecorder) {
	t.Helper()
	sha := strings.Repeat("a", 64)
	themes, _ := json.Marshal(themepacks.Catalog{Schema: 1, Themes: []themepacks.CatalogEntry{
		{ID: "community.stars", Name: "Stars", Version: "1.0.0", ReleaseTag: "v1.0.0", Asset: "stars.mupitheme", SHA256: sha}}})
	apps, _ := json.Marshal(pluginapps.Catalog{Schema: 1, Apps: []pluginapps.CatalogEntry{
		{ID: "community.game", Name: "Game", Description: "A game", Author: "MuPiBox", Category: "games", Icon: "examples/game/cover.png",
			Version: "1.0.0", ReleaseTag: "v1.0.0", Asset: "game.mupiapp", SHA256: sha, Permissions: []string{}}}})
	github := &fakeGitHub{asked: map[string]int{}, files: map[string][]byte{
		"catalog/themes.json": themes, "catalog/apps.json": apps, "examples/game/cover.png": []byte("\x89PNG\r\n\x1a\n0000"),
		"catalog/theme-previews/community.stars-home.webp": storeTestWebP,
		"themes/community.stars/assets/preview.jpg":        []byte("\xff\xd8\xff\xe0 small preview"),
		"catalog/theme-previews/community.html-home.webp":  []byte("<html>not a picture</html>")}}
	t.Setenv("MUPIBOX_THEMES_DIR", t.TempDir())
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	oldThemes, oldApps := newCommunityThemeCatalogService, newPluginAppCatalogService
	newCommunityThemeCatalogService = func() *themepacks.CatalogService {
		return &themepacks.CatalogService{Client: &http.Client{Transport: github}}
	}
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		return &pluginapps.CatalogService{Client: &http.Client{Transport: github}}
	}
	t.Cleanup(func() { newCommunityThemeCatalogService, newPluginAppCatalogService = oldThemes, oldApps })
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, NASIndexDir: t.TempDir()}
	handler := api.Handler()
	var cookie *http.Cookie
	call := func(method, url, body string, login bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewReader([]byte(body)))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if login {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if r := call("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin-pass1"}`, false); r.Code != 200 {
		t.Fatalf("password %d %s", r.Code, r.Body)
	}
	for _, c := range call("POST", "/api/admin/login", `{"password":"secure-admin-pass1"}`, false).Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("login failed")
	}
	return github, api, call
}

func TestBoxLoadsAndKeepsStorePictures(t *testing.T) {
	github, api, call := pictureTestAPI(t)
	const home, file = "/api/admin/themes/catalog/community.stars/pictures/home", "catalog/theme-previews/community.stars-home.webp"
	if r := call("GET", home, "", false); r.Code == 200 || github.asked[file] != 0 {
		t.Fatalf("picture without Admin login: %d", r.Code)
	}
	for range 3 {
		r := call("GET", home, "", true)
		if r.Code != 200 || r.Header().Get("Content-Type") != "image/webp" || !bytes.Equal(r.Body.Bytes(), storeTestWebP) {
			t.Fatalf("picture %d %q", r.Code, r.Header())
		}
	}
	if github.asked[file] != 1 {
		t.Fatalf("asked %d times", github.asked[file])
	}
	// A theme without its own picture still has the one of its package.
	if r := call("GET", "/api/admin/themes/catalog/community.stars/pictures/player", "", true); r.Code != 200 || r.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("package preview %d", r.Code)
	}
	if r := call("GET", "/api/admin/community-plugin-catalog/community.game/icon", "", true); r.Code != 200 || r.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("app picture %d %s", r.Code, r.Body)
	}
	// A picture that does not exist is not asked for again at once.
	for range 2 {
		if r := call("GET", "/api/admin/themes/catalog/community.stars/pictures/night", "", true); r.Code != 404 {
			t.Fatalf("missing picture %d", r.Code)
		}
	}
	if n := github.asked["catalog/theme-previews/community.stars-night.webp"]; n != 1 {
		t.Fatalf("asked for a missing picture %d times", n)
	}
	// Never anything but a picture, never an address of someone else.
	if r := call("GET", "/api/admin/themes/catalog/community.html/pictures/home", "", true); r.Code != 502 || strings.Contains(r.Body.String(), "html") {
		t.Fatalf("no picture %d %s", r.Code, r.Body)
	}
	for _, url := range []string{"community.stars/pictures/secret", "community..%2F..%2Fx/pictures/home", "ocean/pictures/home"} {
		if r := call("GET", "/api/admin/themes/catalog/"+url, "", true); r.Code != 404 {
			t.Fatalf("%s: %d", url, r.Code)
		}
	}
	// Old copies are loaded again, and still shown while GitHub is away.
	kept, _ := filepath.Glob(filepath.Join(api.NASIndexDir, "catalog-pictures", "*"))
	if len(kept) != 3 {
		t.Fatalf("kept %q", kept)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, path := range kept {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	github.down = true
	if r := call("GET", home, "", true); r.Code != 200 || github.asked[file] != 2 {
		t.Fatalf("old copy %d, asked %d times", r.Code, github.asked[file])
	}
	github.down = false
	if r := call("GET", home, "", true); r.Code != 200 || github.asked[file] != 3 {
		t.Fatalf("new copy %d, asked %d times", r.Code, github.asked[file])
	}
}

func TestStoreShowsPicturesFromInsideAnApp(t *testing.T) {
	github, api, call := pictureTestAPI(t)
	sum := func(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:8]) }
	second := append(bytes.Clone(storeTestWebP), 1)
	const root, first = "/api/admin/community-plugin-catalog/community.game/pictures/", "catalog/app-previews/community.game-1.webp"
	github.files[first] = storeTestWebP
	github.files["catalog/app-previews/community.game-2.webp"] = second
	github.files["catalog/app-previews/community.game-3.webp"] = second
	github.files["catalog/app-previews.json"] = []byte(`{"schema":1,"later":true,"apps":{"community.other":7,"community.game":["` +
		sum(storeTestWebP) + `","` + sum(second) + `","` + sum([]byte("replaced")) + `"]}}`)
	if r := call("GET", root+"1", "", false); r.Code == 200 || github.asked[first] != 0 {
		t.Fatalf("picture without Admin login: %d", r.Code)
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog", "", true); r.Code != 200 || !strings.Contains(r.Body.String(), `"previews":["`+sum(storeTestWebP)) {
		t.Fatalf("catalog without pictures %d %s", r.Code, r.Body)
	}
	for number, want := range map[string][]byte{"1": storeTestWebP, "2": second} {
		for range 2 {
			if r := call("GET", root+number, "", true); r.Code != 200 || !bytes.Equal(r.Body.Bytes(), want) {
				t.Fatalf("picture %s: %d %s", number, r.Code, r.Body)
			}
		}
	}
	if github.asked[first] != 1 {
		t.Fatalf("asked %d times", github.asked[first])
	}
	// Picture 3 is not what the index says: neither shown nor kept.
	if r := call("GET", root+"3", "", true); r.Code != 502 {
		t.Fatalf("changed picture %d", r.Code)
	}
	if kept, _ := filepath.Glob(filepath.Join(api.NASIndexDir, "catalog-pictures", "*")); len(kept) != 2 {
		t.Fatalf("kept %q", kept)
	}
	for _, url := range []string{root + "0", root + "4", root + "9", root + "x", strings.Replace(root, "game", "other", 1) + "1"} {
		if r := call("GET", url, "", true); r.Code != 404 {
			t.Fatalf("%s: %d", url, r.Code)
		}
	}
}

func TestStoreForgetsUnusedPictures(t *testing.T) {
	p := (&API{NASIndexDir: t.TempDir()}).newCatalogPictures()
	p.keep("old", storeTestWebP)
	long := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(p.dir, "old"), long, long); err != nil {
		t.Fatal(err)
	}
	p.keep("new", storeTestWebP)
	if p.kept("old", 0) != nil || p.kept("new", 0) == nil {
		t.Fatal("unused picture kept or new one lost")
	}
}

func TestThemesAreRatedLikeApps(t *testing.T) {
	_, _, call := pictureTestAPI(t)
	old := ratingClient
	t.Cleanup(func() { ratingClient = old })
	var sent []string
	ratingClient = ratingDoerFunc(func(r *http.Request) (*http.Response, error) {
		var vote struct {
			AppID string `json:"app_id"`
			Liked bool   `json:"liked"`
		}
		_ = json.NewDecoder(r.Body).Decode(&vote)
		sent = append(sent, vote.AppID)
		data, _ := json.Marshal(ratingResult{AppID: vote.AppID, Count: 1, Liked: vote.Liked})
		return pluginCatalogResponse(200, data), nil
	})
	const vote = `{"liked":true,"accept_processing":true}`
	for _, id := range []string{"community.game", "community.stars"} {
		if r := call("POST", "/api/admin/plugin-apps/catalog/"+id+"/rating", vote, true); r.Code != 200 || !strings.Contains(r.Body.String(), `"`+id+`":true`) {
			t.Fatalf("%s: %d %s", id, r.Code, r.Body)
		}
	}
	if r := call("POST", "/api/admin/plugin-apps/catalog/community.unknown/rating", vote, true); r.Code != 404 || len(sent) != 2 {
		t.Fatalf("unknown entry rated: %d, sent %q", r.Code, sent)
	}
}
