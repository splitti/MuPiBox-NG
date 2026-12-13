package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

// A NAS with selected photo folders that is not connected: the gallery
// shows the box's own photos (found anywhere below Fotos) and names the NAS.
func TestGalleryFallsBackToLocalPhotosWhenNASIsUnavailable(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	music := t.TempDir()
	api.MusicDir = music
	api.GalleryDir = filepath.Join(music, "Fotos")
	fotos := api.GalleryDir
	for _, dir := range []string{"2024/Urlaub", "@eaDir", ".versteckt", "Privat", "Leer"} {
		if err := os.MkdirAll(filepath.Join(fotos, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeColoringTestPNG(t, filepath.Join(fotos, "Lose.png"))
	writeColoringTestPNG(t, filepath.Join(fotos, "2024", "Urlaub", "Strand.jpg"))
	writeColoringTestPNG(t, filepath.Join(fotos, "@eaDir", "Vorschau.jpg"))
	writeColoringTestPNG(t, filepath.Join(fotos, ".versteckt", "Geheim.jpg"))
	writeColoringTestPNG(t, filepath.Join(fotos, "Privat", "Privat.jpg"))
	if err := os.WriteFile(filepath.Join(fotos, "Privat", ".nomedia"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeColoringTestPNG(t, filepath.Join(outside, "Draussen.jpg"))
	if err := os.Symlink(outside, filepath.Join(fotos, "Link")); err != nil {
		t.Fatal(err)
	}
	// Local photos deliberately deselected; only the (offline) NAS is used.
	if _, err := db.SaveGalleryLocalFolders([]string{}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveNASMounts([]store.NASMount{{ID: "nas-on", Name: "Keller", Server: "nas", Share: "x",
		AuthMode: "guest", Enabled: true, GalleryPaths: []string{"Bilder"}, GalleryPathsConfigured: true}}); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	get := func(uri string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, uri, nil))
		return r
	}
	var list struct {
		Albums   []galleryAlbum `json:"albums"`
		Fallback *galleryAlbum  `json:"fallback"`
		Warnings []string       `json:"warnings"`
	}
	if err := json.Unmarshal(get("/api/gallery/albums").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Albums) != 1 || !list.Albums[0].Fallback || list.Albums[0].Source != galleryFallbackSource ||
		list.Albums[0].Name != "Fotos auf der Box" || list.Albums[0].Count != 2 {
		t.Fatalf("expected the local fallback album: %#v", list.Albums)
	}
	if list.Fallback == nil || list.Fallback.PhotosURL != list.Albums[0].PhotosURL {
		t.Fatalf("the screensaver needs the fallback separately: %#v", list.Fallback)
	}
	if len(list.Warnings) != 1 || !strings.Contains(list.Warnings[0], "Keller") {
		t.Fatalf("the unavailable NAS must be named: %#v", list.Warnings)
	}
	photos := galleryFirstPage(t, get, list.Albums[0])
	if len(photos) != 2 || photos[0].Title != "Lose" || photos[1].Title != "Strand" {
		t.Fatalf("fallback must find photos in subfolders, skipping hidden/system/.nomedia/symlinks: %#v", photos)
	}
	for _, photo := range photos {
		if got := get(photo.URL); got.Code != http.StatusOK {
			t.Fatalf("fallback photo %s not served: %d", photo.URL, got.Code)
		}
	}
	for _, uri := range []string{
		"/api/gallery/image/fallback/" + gallerySelectedKey("@eaDir") + "/Vorschau.jpg",
		"/api/gallery/image/fallback/" + gallerySelectedKey(".versteckt") + "/Geheim.jpg",
		"/api/gallery/image/fallback/" + gallerySelectedKey("Link") + "/Draussen.jpg",
		"/api/gallery/image/fallback/" + gallerySelectedKey("../Fotos") + "/Lose.png",
		"/api/gallery/image/fallback/Fotos/Lose.png",
		"/api/gallery/album/fallback/anderes",
	} {
		if got := get(uri); got.Code == http.StatusOK {
			t.Errorf("fallback served an excluded path: %s", uri)
		}
	}
}

// Nothing unavailable and local photos listed anyway: no extra album.
func TestGalleryFallbackStaysOutOfTheListWhenLocalAlbumsExist(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	root := t.TempDir()
	api.GalleryDir = root
	if err := os.MkdirAll(filepath.Join(root, "Garten"), 0700); err != nil {
		t.Fatal(err)
	}
	writeColoringTestPNG(t, filepath.Join(root, "Garten", "Rose.png"))
	r := httptest.NewRecorder()
	api.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil))
	var list struct {
		Albums   []galleryAlbum `json:"albums"`
		Fallback *galleryAlbum  `json:"fallback"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Albums) != 1 || list.Albums[0].Name != "Garten" || list.Albums[0].Fallback {
		t.Fatalf("unexpected albums %#v", list.Albums)
	}
	if list.Fallback == nil || list.Fallback.Count != 1 {
		t.Fatalf("screensaver fallback missing: %#v", list.Fallback)
	}
}

func TestGalleryPhotoPagesAndListingCache(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	root := t.TempDir()
	api.GalleryDir = root
	album := filepath.Join(root, "Viele")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.png", "b.png", "c.png", "d.png", "e.png"} {
		writeColoringTestPNG(t, filepath.Join(album, name))
	}
	handler := api.Handler()
	get := func(uri string) map[string]any {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, uri, nil))
		var body map[string]any
		if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %d %s", uri, r.Code, r.Body.String())
		}
		return body
	}
	first := get("/api/gallery/album/local/Viele?page=1&size=2")
	if len(first["photos"].([]any)) != 2 || first["has_more"] != true || first["total"].(float64) != 5 {
		t.Fatalf("first page: %#v", first)
	}
	last := get("/api/gallery/album/local/Viele?page=3&size=2")
	if len(last["photos"].([]any)) != 1 || last["has_more"] != false {
		t.Fatalf("last page: %#v", last)
	}
	beyond := get("/api/gallery/album/local/Viele?page=9&size=2")
	if len(beyond["photos"].([]any)) != 0 || beyond["has_more"] != false {
		t.Fatalf("page beyond the end: %#v", beyond)
	}
}

// Overlapping short resolutions never block a healthy share; only one that
// has been running longer than the timeout does.
func TestGalleryNASClaimOnlyRefusesBehindABlockedResolution(t *testing.T) {
	previous := gallerySourceTimeout
	gallerySourceTimeout = 50 * time.Millisecond
	t.Cleanup(func() { gallerySourceTimeout = previous })
	api := &API{}
	first, ok := api.galleryClaimNAS("nas-a")
	if !ok {
		t.Fatal("first claim refused")
	}
	for i := 0; i < 3; i++ {
		time.Sleep(30 * time.Millisecond)
		next, ok := api.galleryClaimNAS("nas-a")
		if !ok {
			t.Fatalf("overlapping claim %d refused", i)
		}
		api.galleryReleaseNAS("nas-a", first)
		first = next
	}
	time.Sleep(80 * time.Millisecond) // "first" is now blocked for too long
	if _, ok := api.galleryClaimNAS("nas-a"); ok {
		t.Fatal("claim allowed behind a blocked resolution")
	}
	if _, ok := api.galleryClaimNAS("nas-b"); !ok {
		t.Fatal("another share must not be affected")
	}
	api.galleryReleaseNAS("nas-a", first)
	if _, ok := api.galleryClaimNAS("nas-a"); !ok {
		t.Fatal("claim refused after the blocked resolution ended")
	}
}
