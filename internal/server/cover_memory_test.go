package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/artwork"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestCoverMemoryOnlyLocalArtworkAndPerGamePermissions(t *testing.T) {
	root := t.TempDir()
	remote := t.TempDir()
	makeFile := func(path string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte("cover"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	one := makeFile(filepath.Join(root, "one.jpg"))
	two := makeFile(filepath.Join(root, "two.jpg"))
	remoteCover := makeFile(filepath.Join(remote, "nas.jpg"))
	lib := &library.Library{Root: root, Roots: []string{root, remote}, Folders: []library.Folder{
		{ID: "one", Source: "", Cover: "/api/cover/one", CoverPath: one},
		{ID: "two", Source: "", Cover: "/api/cover/two", CoverPath: two},
		{ID: "duplicate", Source: "", Cover: "/api/cover/duplicate", CoverPath: one},
		{ID: "nas", Source: "nas", Cover: "/api/cover/nas", CoverPath: remoteCover},
		{ID: "missing", Source: "", Cover: "/api/cover/missing", CoverPath: filepath.Join(root, "not-exists.jpg")},
		{ID: "default", Source: "", Cover: library.DefaultCover},
	}}
	got := localCoverMemoryCards(lib)
	if len(got) != 2 {
		t.Fatalf("want two unique local covers, got %+v", got)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   store.AudioSettings{MaxVolume: 60, StartupVolume: 20},
		Display: store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{
			Enabled: true, AllowedGames: []string{"cover-memory"},
		}},
	})
	if _, err := db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: lib}
	mux := http.NewServeMux()
	api.registerCoverMemoryRoute(mux)
	call := func(addr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/games/cover-memory", nil)
		req.RemoteAddr = addr
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	if w := call("192.168.249.33:1234"); w.Code != http.StatusForbidden {
		t.Fatalf("remote request status %d, expected 403", w.Code)
	}
	w := call("127.0.0.1:12345")
	if w.Code != http.StatusOK {
		t.Fatalf("local request status: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cover pool should not be cached")
	}
	var body struct {
		Covers    []coverMemoryCard `json:"covers"`
		Available int               `json:"available"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Available != 2 || len(body.Covers) != 2 {
		t.Fatalf("wrong local pool: %+v", body)
	}
	for _, c := range body.Covers {
		if c.ID != "one" && c.ID != "two" {
			t.Errorf("external/duplicate card leaked: %+v", c)
		}
	}
	cfg.Services.Games.AllowedGames = []string{"memory"}
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if w := call("127.0.0.1:12345"); w.Code != http.StatusForbidden {
		t.Fatalf("disabled game still accessible: %d", w.Code)
	}
}

func TestCoverMemoryIncludesOnlyExistingOfflineArtworkCache(t *testing.T) {
	dir := t.TempDir()
	file := "0123456789abcdef0123456789abcdef.jpg"
	for name, contents := range map[string]string{
		file:         "image",
		"unsafe.jpg": "bad",
		"0123456789abcdef0123456789abcdef.tmp-123": "pending",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cards := cachedCoverMemoryCards(dir)
	if len(cards) != 1 || cards[0].Cover != "/api/artwork/"+file {
		t.Fatalf("unexpected cached artwork: %+v", cards)
	}
	if len(cachedCoverMemoryCards(filepath.Join(dir, "missing"))) != 0 {
		t.Fatal("missing cache should be empty")
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Display:  store.DisplaySettings{Brightness: 80},
		Audio:    store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true, AllowedGames: []string{"cover-memory"}}},
	})
	if _, err := db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, ArtworkCache: artwork.New(dir)}
	mux := http.NewServeMux()
	api.registerCoverMemoryRoute(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/games/cover-memory", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("cached route: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Covers []coverMemoryCard `json:"covers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Covers) != 1 || body.Covers[0].Cover != "/api/artwork/"+file {
		t.Fatalf("wrong cached response: %+v", body)
	}
}

func TestCoverMemoryNoLocalArtworkReturnsEmptyPool(t *testing.T) {
	api := &API{Library: &library.Library{}}
	if cards := localCoverMemoryCards(api.librarySnapshot()); len(cards) != 0 {
		t.Fatalf("want empty library, got %+v", cards)
	}
}

func TestCoverMemoryUsesOnlyThisBoxsOwnLibraryAndCache(t *testing.T) {
	// Simulate two independent NG installations with the same API process
	// but different library and artwork-cache directories.
	makeBox := func(id string) (*API, func()) {
		t.Helper()
		root := t.TempDir()
		artworkDir := t.TempDir()
		folderCover := filepath.Join(root, id+".jpg")
		if err := os.WriteFile(folderCover, []byte("test-image"), 0600); err != nil {
			t.Fatal(err)
		}
		cacheName := map[string]string{
			"a": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jpg",
			"b": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.jpg",
		}[id]
		if err := os.WriteFile(filepath.Join(artworkDir, cacheName), []byte("cached"), 0600); err != nil {
			t.Fatal(err)
		}
		db, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		cfg := store.NormalizeBoxSettings(store.BoxSettings{
			Language: "de", AdminLanguage: "de", Theme: "modern-dark",
			Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
			Display: store.DisplaySettings{Brightness: 80},
			Services: store.ServiceSettings{Games: store.GamesServiceSettings{
				Enabled: true, AllowedGames: []string{"cover-memory"},
			}},
		})
		if _, err := db.EnsureBoxSettings(cfg); err != nil {
			t.Fatal(err)
		}
		lib := &library.Library{Root: root, Roots: []string{root}, Folders: []library.Folder{{
			ID: id, Cover: "/api/cover/" + id, CoverPath: folderCover,
		}}}
		return &API{Store: db, Library: lib, ArtworkCache: artwork.New(artworkDir)}, func() { db.Close() }
	}
	left, closeLeft := makeBox("a")
	defer closeLeft()
	right, closeRight := makeBox("b")
	defer closeRight()
	request := func(api *API) []coverMemoryCard {
		t.Helper()
		mux := http.NewServeMux()
		api.registerCoverMemoryRoute(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/games/cover-memory", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("request failed: %d %s", w.Code, w.Body.String())
		}
		var body struct {
			Covers []coverMemoryCard `json:"covers"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Covers
	}
	a := request(left)
	b := request(right)
	if len(a) != 2 || len(b) != 2 {
		t.Fatalf("expected local and cached art on each box: %v / %v", a, b)
	}
	idsA := map[string]bool{}
	for _, item := range a {
		idsA[item.ID] = true
	}
	if !idsA["a"] || !idsA["cache:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jpg"] {
		t.Fatalf("box A missing its own art: %+v", a)
	}
	for _, item := range b {
		if idsA[item.ID] {
			t.Fatalf("box B leaked box A artwork: %+v vs %+v", a, b)
		}
	}
}
