package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/store"
)

func mockGalleryImmich(t *testing.T) (*API, *httptest.Server) {
	t.Helper()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "gallery-secret" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/albums":
			_ = json.NewEncoder(w).Encode([]immichAlbum{
				{ID: "album-public", AlbumName: "Sommerferien", AssetCount: 3, AlbumThumbnailAssetID: "image-one"},
				{ID: "album-private", AlbumName: "Privat", AssetCount: 1, AlbumThumbnailAssetID: "private-image"},
			})
		case "/api/search/metadata":
			var request struct {
				AlbumIDs []string `json:"albumIds"`
				Page     int      `json:"page"`
				Size     int      `json:"size"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			if len(request.AlbumIDs) != 1 || request.AlbumIDs[0] != "album-public" || request.Page < 1 || request.Page > 2 {
				t.Errorf("unexpected request %+v", request)
			}
			// Like Immich: "total" counts only this page, nextPage is
			// null on the last one.
			if request.Page == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"assets": map[string]any{"total": 2, "count": 2, "nextPage": "2", "items": []immichAsset{
						{ID: "image-one", Type: "IMAGE", OriginalFileName: "Eins.jpg"},
						{ID: "video-one", Type: "VIDEO", OriginalFileName: "Film.mp4"},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"assets": map[string]any{"total": 1, "count": 1, "nextPage": nil, "items": []immichAsset{
					{ID: "image-two", Type: "IMAGE", OriginalFileName: "Zwei.jpg"},
				}},
			})
		case "/api/search/statistics":
			var request struct {
				AlbumIDs []string `json:"albumIds"`
				Type     string   `json:"type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Type != "IMAGE" {
				t.Errorf("statistics must count images only: %+v %v", request, err)
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"total": 2})
		case "/api/assets/image-one/thumbnail":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("mock-jpeg"))
		default:
			http.NotFound(w, r)
		}
	}))
	api, db := enabledGalleryAPI(t)
	t.Cleanup(func() { db.Close(); remote.Close() })
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.ImmichEnabled = true
	settings.Services.Gallery.ImmichURL = remote.URL
	settings.Services.Gallery.ImmichAlbums = []string{"album-public"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveGalleryImmichKey("gallery-secret"); err != nil {
		t.Fatal(err)
	}
	api.GalleryDir = t.TempDir()
	return api, remote
}

func TestGalleryImmichSelectedAndSignedImages(t *testing.T) {
	api, _ := mockGalleryImmich(t)
	handler := api.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	albumsResponse := get("/api/gallery/albums")
	if albumsResponse.Code != http.StatusOK {
		t.Fatalf("albums %s", albumsResponse.Body.String())
	}
	var albums struct {
		Albums []galleryAlbum `json:"albums"`
	}
	if err := json.Unmarshal(albumsResponse.Body.Bytes(), &albums); err != nil {
		t.Fatal(err)
	}
	if len(albums.Albums) != 1 || albums.Albums[0].Name != "Sommerferien" || !albums.Albums[0].Paged ||
		albums.Albums[0].PhotosURL != "/api/gallery/immich/album/album-public" {
		t.Fatalf("unexpected albums %+v", albums)
	}
	if albums.Albums[0].Count != 2 {
		t.Fatalf("album count must exclude videos: %d", albums.Albums[0].Count)
	}
	if strings.Contains(albumsResponse.Body.String(), "gallery-secret") || strings.Contains(albumsResponse.Body.String(), "album-private") {
		t.Fatal("leaked secret or a non-selected album")
	}
	// Immich thumbnails are WebP on stock servers and cannot be decoded by
	// the Pi's Qt imageformats plugins. Album cards must request JPEG previews.
	cover := albums.Albums[0].Cover
	if !strings.Contains(cover, "size=preview") {
		t.Fatalf("album cover must use Qt-supported JPEG preview: %q", cover)
	}
	coverResult := get(cover)
	if coverResult.Code != http.StatusOK || coverResult.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("JPEG album cover not available: %d %q", coverResult.Code, coverResult.Header().Get("Content-Type"))
	}
	if get("/api/gallery/immich/album/album-private").Code == http.StatusOK {
		t.Fatal("non-selected album accessible")
	}
	page := get("/api/gallery/immich/album/album-public?page=1&size=120")
	if page.Code != http.StatusOK {
		t.Fatal(page.Body.String())
	}
	var body struct {
		Photos  []galleryPhoto `json:"photos"`
		HasMore bool           `json:"has_more"`
	}
	if err := json.Unmarshal(page.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Photos) != 1 || !body.HasMore {
		t.Fatalf("only images and a following page expected, got %+v", body)
	}
	var second struct {
		Photos  []galleryPhoto `json:"photos"`
		HasMore bool           `json:"has_more"`
	}
	if err := json.Unmarshal(get("/api/gallery/immich/album/album-public?page=2&size=120").Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Photos) != 1 || second.Photos[0].Title != "Zwei.jpg" || second.HasMore {
		t.Fatalf("second page must end the album: %+v", second)
	}
	url := body.Photos[0].URL
	if strings.Contains(url, "gallery-secret") {
		t.Fatal("key in URL")
	}
	img := get(url)
	if img.Code != 200 || img.Body.String() != "mock-jpeg" || img.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("preview: %d %s", img.Code, img.Body.String())
	}
	if get(strings.Split(url, "&sig=")[0]).Code == 200 {
		t.Fatal("unsigned image URL accepted")
	}
	if get(strings.Replace(url, "album-public", "album-private", 1)).Code == 200 {
		t.Fatal("forbidden album image URL accepted")
	}
	if get(strings.Replace(url, "image-one", "private-image", 1)).Code == 200 {
		t.Fatal("tampered asset ID accepted")
	}
	settings, _, _ := api.Store.LoadBoxSettings()
	settings.Services.Gallery.ImmichAlbums = []string{}
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if get(url).Code == 200 {
		t.Fatal("removed album image still accessible")
	}
}

func TestGalleryImmichCredentialRoutesAndValidation(t *testing.T) {
	api, _ := mockGalleryImmich(t)
	handler := api.Handler()
	// Existing Admin credential policy disallows key writes without an Admin password.
	request := httptest.NewRequest("PUT", "/api/admin/gallery/immich/key", bytes.NewBufferString(`{"key":"new-key"}`))
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != http.StatusConflict {
		t.Fatalf("key write without password: %d", w.Code)
	}
	key, ok, err := api.Store.LoadGalleryImmichKey()
	if err != nil || !ok || key != "gallery-secret" {
		t.Fatalf("key changed after denied write: %q %v", key, err)
	}
	for _, raw := range []string{"http://user:pass@localhost:2283", "file:///tmp/server", "http://localhost:2283/badpath", "http://localhost:2283?token=x"} {
		if err := validateImmichURL(raw); err == nil {
			t.Errorf("accepted invalid URL %q", raw)
		}
	}
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, httptest.NewRequest("GET", "/api/admin/gallery/immich/status", nil))
	if strings.Contains(status.Body.String(), "gallery-secret") {
		t.Fatal("status leaked API key")
	}
	if _, err := io.ReadAll(status.Body); err != nil {
		t.Fatal(err)
	}
}

func TestGalleryImmichInvalidPreviewRedirectNotFollowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.org/steal", http.StatusFound)
	}))
	defer server.Close()
	cfg := immichGalleryConfig{URL: server.URL, Key: "gallery-secret"}
	if err := immichCall(t.Context(), cfg, "GET", "/albums", nil, &[]immichAlbum{}); err == nil {
		t.Fatal("redirect should not be followed")
	}
}

func TestGalleryImmichKeyStorage(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveGalleryImmichKey("test-key"); err != nil {
		t.Fatal(err)
	}
	key, ok, err := db.LoadGalleryImmichKey()
	if err != nil || !ok || key != "test-key" {
		t.Fatalf("stored key %q %v", key, err)
	}
	if err := db.SaveGalleryImmichKey(""); err != nil {
		t.Fatal(err)
	}
	key, ok, err = db.LoadGalleryImmichKey()
	if err != nil || ok || key != "" {
		t.Fatal("key not removed")
	}
}

// An Immich server that does not answer must neither hold up the local
// albums nor be asked again on every gallery or screensaver start.
func TestGalleryImmichUnreachableDoesNotBlockTheGallery(t *testing.T) {
	previous := gallerySourceTimeout
	gallerySourceTimeout = 300 * time.Millisecond
	t.Cleanup(func() { gallerySourceTimeout = previous })
	var calls atomic.Int32
	release := make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-release
	}))
	t.Cleanup(func() { close(release); remote.Close() })
	api, db := enabledGalleryAPI(t)
	t.Cleanup(func() { db.Close() })
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.ImmichEnabled = true
	settings.Services.Gallery.ImmichURL = remote.URL
	settings.Services.Gallery.ImmichAlbums = []string{"album-public"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveGalleryImmichKey("gallery-secret"); err != nil {
		t.Fatal(err)
	}
	api.GalleryDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(api.GalleryDir, "Zuhause"), 0700); err != nil {
		t.Fatal(err)
	}
	writeColoringTestPNG(t, filepath.Join(api.GalleryDir, "Zuhause", "Bild.png"))
	handler := api.Handler()
	list := func() (time.Duration, string) {
		started := time.Now()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil))
		return time.Since(started), w.Body.String()
	}
	took, body := list()
	if took > 2*time.Second || !strings.Contains(body, "Zuhause") || !strings.Contains(body, "Immich ist nicht erreichbar") {
		t.Fatalf("slow Immich blocked the gallery (%s): %s", took, body)
	}
	took, body = list()
	if took > 200*time.Millisecond || calls.Load() != 1 || !strings.Contains(body, "Immich ist nicht erreichbar") {
		t.Fatalf("Immich asked again right after a failure (%s, %d calls): %s", took, calls.Load(), body)
	}
}

func TestImmichHasMoreWithoutReliableTotal(t *testing.T) {
	for _, tc := range []struct {
		next  string
		items int
		want  bool
	}{
		{`"2"`, 120, true}, {`null`, 120, false}, {`""`, 3, false}, {``, 120, true}, {``, 40, false},
	} {
		if got := immichHasMore(json.RawMessage(tc.next), tc.items, 120); got != tc.want {
			t.Errorf("nextPage %q with %d items: got %v", tc.next, tc.items, got)
		}
	}
}

// Real API keys often lack asset.statistics: photos are then counted by
// paging, so video-only albums disappear and counts exclude videos.
func TestGalleryImmichCountsPhotosWithoutStatisticsPermission(t *testing.T) {
	var statsCalls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/albums":
			_ = json.NewEncoder(w).Encode([]immichAlbum{
				{ID: "album-mixed", AlbumName: "Gemischt", AssetCount: 4, UpdatedAt: "t1"},
				{ID: "album-videos", AlbumName: "Nur Videos", AssetCount: 3, UpdatedAt: "t1"},
			})
		case "/api/search/statistics":
			statsCalls.Add(1)
			http.Error(w, `{"message":"Missing required permission: asset.statistics"}`, http.StatusForbidden)
		case "/api/search/metadata":
			var request struct {
				AlbumIDs []string `json:"albumIds"`
				Page     int      `json:"page"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			items := []immichAsset{}
			var next any
			if request.AlbumIDs[0] == "album-mixed" {
				items = []immichAsset{{ID: "a1", Type: "IMAGE"}, {ID: "a2", Type: "IMAGE"}}
				if request.Page == 1 {
					next = "2"
				} else {
					items = []immichAsset{{ID: "a3", Type: "IMAGE"}}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"assets": map[string]any{"items": items, "nextPage": next}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(remote.Close)
	api, db := enabledGalleryAPI(t)
	t.Cleanup(func() { db.Close() })
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.ImmichEnabled = true
	settings.Services.Gallery.ImmichURL = remote.URL
	settings.Services.Gallery.ImmichAlbums = []string{"album-mixed", "album-videos"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveGalleryImmichKey("gallery-secret"); err != nil {
		t.Fatal(err)
	}
	api.GalleryDir = t.TempDir()
	afterFirst := int32(0)
	for round := 0; round < 2; round++ {
		albums, err := api.galleryImmichAlbums(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		if len(albums) != 1 || albums[0].Name != "Gemischt" || albums[0].Count != 3 {
			t.Fatalf("round %d: want only the mixed album with 3 photos: %+v", round, albums)
		}
		if round == 0 {
			afterFirst = statsCalls.Load()
		}
	}
	if afterFirst == 0 || statsCalls.Load() != afterFirst {
		t.Fatalf("statistics must be tried once and then not again: %d, %d calls", afterFirst, statsCalls.Load())
	}
}
