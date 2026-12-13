package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func enabledColoringBookAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
		Services:      store.ServiceSettings{ColoringBook: store.ColoringBookServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		db.Close()
		t.Fatal(err)
	}
	return &API{Store: db, Player: testPlayer(t)}, db
}

func writeColoringTestPNG(t *testing.T, path string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.White)
	img.Set(1, 0, color.Black)
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestRetiredColoringBookNeverExposesNativeHomeItem(t *testing.T) {
	api, db := enabledColoringBookAPI(t)
	defer db.Close()

	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "apps", Labels: map[string]string{"de": "Apps"},
		Rows: []store.Row{{ID: "malbuch", Labels: map[string]string{"de": "Malbuch"}, Provider: "coloring-book"}},
	}}}); err != nil {
		t.Fatal(err)
	}

	if items := api.homeItemsForRow(HomeRowConfig{Provider: "coloring-book"}); len(items) != 0 {
		t.Fatalf("retired native provider exposed: %#v", items)
	}
}

func TestColoringBookTemplatesDiscoverFolderChangesAndServeImages(t *testing.T) {
	api, db := enabledColoringBookAPI(t)
	defer db.Close()

	dir := t.TempDir()
	api.ColoringPagesDir = dir
	firstBytes := writeColoringTestPNG(t, filepath.Join(dir, "MuPi_Bauernhof.png"))
	writeColoringTestPNG(t, filepath.Join(dir, "coloring.png"))
	if err := os.WriteFile(filepath.Join(dir, "not-a-page.txt"), []byte("ignore"), 0644); err != nil {
		t.Fatal(err)
	}

	handler := http.NewServeMux()
	api.registerColoringBookRoutes(handler)
	getTemplates := func() []coloringBookTemplate {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/coloring-book/templates", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("templates status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Directory string                 `json:"directory"`
			Templates []coloringBookTemplate `json:"templates"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Directory != filepath.Base(dir) {
			t.Fatalf("directory=%q want %q", body.Directory, filepath.Base(dir))
		}
		return body.Templates
	}

	templates := getTemplates()
	if len(templates) != 1 {
		t.Fatalf("templates=%#v", templates)
	}
	if templates[0].Title != "MuPi Bauernhof" || templates[0].Filename != "MuPi_Bauernhof.png" {
		t.Fatalf("unexpected template: %#v", templates[0])
	}
	if !strings.HasPrefix(templates[0].Cover, "/api/coloring-book/page/MuPi_Bauernhof.png?v=") {
		t.Fatalf("unexpected cover url: %q", templates[0].Cover)
	}
	if !strings.HasPrefix(templates[0].LineArt, "/api/coloring-book/lineart/MuPi_Bauernhof.png?v=") {
		t.Fatalf("unexpected lineart url: %q", templates[0].LineArt)
	}

	writeColoringTestPNG(t, filepath.Join(dir, "Unterwasser.png"))
	templates = getTemplates()
	if len(templates) != 2 {
		t.Fatalf("new page was not discovered dynamically: %#v", templates)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, templates[0].Cover, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("cover status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), firstBytes) {
		t.Fatal("served cover does not match source image")
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("expected versioned immutable caching, got %q", got)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, templates[0].LineArt, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("lineart status=%d body=%s", rec.Code, rec.Body.String())
	}
	lineArt, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, whiteAlpha := lineArt.At(0, 0).RGBA()
	_, _, _, blackAlpha := lineArt.At(1, 0).RGBA()
	if whiteAlpha != 0 {
		t.Fatalf("white background must become transparent, alpha=%d", whiteAlpha)
	}
	if blackAlpha != 0xffff {
		t.Fatalf("black outline must stay opaque, alpha=%d", blackAlpha)
	}
}

func TestLineArtCacheIsBoundedAndEvictsOldest(t *testing.T) {
	var cache lineArtRenderer
	for i := 0; i < maxLineArtCacheEntries+2; i++ {
		cache.store(string(rune('a'+i)), []byte{byte(i)})
	}
	if len(cache.entries) != maxLineArtCacheEntries {
		t.Fatalf("entries=%d, want %d", len(cache.entries), maxLineArtCacheEntries)
	}
	if _, ok := cache.lookup("a"); ok {
		t.Fatal("oldest entry should have been evicted")
	}
	if data, ok := cache.lookup("f"); !ok || len(data) != 1 {
		t.Fatal("newest entry missing")
	}
	cache.store("huge", make([]byte, maxLineArtCacheBytes+1))
	if _, ok := cache.lookup("huge"); ok {
		t.Fatal("oversized render must not be cached")
	}
}

func TestLineArtRenderIsServedFromCacheOnSecondRequest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.png")
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	var cache lineArtRenderer
	first, err := cache.render(path, info)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	second, err := cache.render(path, info)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("second render must come from cache: err=%v", err)
	}
}
