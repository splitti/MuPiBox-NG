package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/artwork"
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func phase21ArtworkAPI(t *testing.T) (*API, string, string) {
	t.Helper()
	root := t.TempDir()
	album := filepath.Join(root, "Album One")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "track.mp3"), []byte("fake-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	cover := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			cover.SetRGBA(x, y, color.RGBA{B: 200, A: 255})
		}
	}
	var autoCover bytes.Buffer
	if err := png.Encode(&autoCover, cover); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "cover.png"), autoCover.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("folders=%d", len(lib.Folders))
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	nav := store.Navigation{Categories: []store.Category{{
		ID: "music", Labels: map[string]string{"en": "Music"}, Rows: []store.Row{{
			ID: "local-row", Labels: map[string]string{"en": "My collection"}, Provider: "local-library", SourceType: "library", Collection: true,
		}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	api := &API{Store: db, Library: lib, Player: player, ArtworkCache: artwork.New(t.TempDir())}
	return api, lib.Folders[0].ID, "Album One"
}

func phase21UploadCover(t *testing.T, h http.Handler, kind, id string, c color.RGBA) userMediaArtworkStatus {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("cover", "cover.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/media-artwork?kind=" + kind + "&id=" + strings.ReplaceAll(id, " ", "+")
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload %s/%s: %d %s", kind, id, rec.Code, rec.Body.String())
	}
	var status userMediaArtworkStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestPhase21CollectionArtworkOverridesAndRestoresFallback(t *testing.T) {
	api, _, _ := phase21ArtworkAPI(t)
	h := api.Handler()
	row, ok := api.collectionRow("local-row")
	if !ok {
		t.Fatal("collection row missing")
	}
	children := prepareCollectionChildren(row, api.homeItemsForRow(row))
	before := api.collectionHomeItem(row, children).Cover
	if !strings.HasPrefix(before, "/api/cover/") {
		t.Fatalf("expected scanned fallback cover, got %q", before)
	}

	status := phase21UploadCover(t, h, "collection", "local-row", color.RGBA{R: 220, A: 255})
	if !status.HasCustom || !strings.HasPrefix(status.CustomCover, "/api/artwork/") {
		t.Fatalf("unexpected custom status: %#v", status)
	}
	if got := api.collectionHomeItem(row, children).Cover; got != status.CustomCover {
		t.Fatalf("collection cover=%q want %q", got, status.CustomCover)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/admin/media-artwork?kind=collection&id=local-row", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if got := api.collectionHomeItem(row, children).Cover; got != before {
		t.Fatalf("fallback was not restored: got %q want %q", got, before)
	}
}

func TestPhase21LocalFolderArtworkOverridesBrowseAndPlaybackCover(t *testing.T) {
	api, folderID, path := phase21ArtworkAPI(t)
	status := phase21UploadCover(t, api.Handler(), "local-directory", path, color.RGBA{G: 220, A: 255})
	if !status.HasCustom {
		t.Fatalf("expected custom local cover: %#v", status)
	}
	items := api.localLibraryItems(HomeRowConfig{Provider: "local-library", SourceType: "path", SourceRef: path})
	if len(items) != 1 {
		t.Fatalf("items=%d", len(items))
	}
	if items[0].ID != folderID || items[0].Cover != status.CustomCover {
		t.Fatalf("local item did not use override: %#v", items[0])
	}
	if items[0].Command.Cover != status.CustomCover {
		t.Fatalf("playback command cover=%q want %q", items[0].Command.Cover, status.CustomCover)
	}
	selected, ok := api.selectedLocalPathItem(path)
	if !ok || selected.Cover != status.CustomCover {
		t.Fatalf("selected local path did not use override: ok=%v item=%#v", ok, selected)
	}
}

func TestPhase21ArtworkUploadRejectsNonImage(t *testing.T) {
	api, _, _ := phase21ArtworkAPI(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("cover", "cover.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("not an image"))
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/media-artwork?kind=collection&id=local-row", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
