package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func enabledGalleryAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: store.ServiceSettings{Gallery: store.GalleryServiceSettings{Enabled: true, NASFolder: "Fotos"}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		db.Close()
		t.Fatal(err)
	}
	return &API{Store: db, Player: testPlayer(t)}, db
}

// galleryFirstPage fetches the first photo page behind an album's photos_url.
func galleryFirstPage(t *testing.T, get func(string) *httptest.ResponseRecorder, album galleryAlbum) []galleryPhoto {
	t.Helper()
	if !album.Paged || album.PhotosURL == "" || len(album.Photos) != 0 {
		t.Fatalf("album lists must carry a photos_url, not the photos: %#v", album)
	}
	res := get(album.PhotosURL + "?page=1&size=120")
	if res.Code != http.StatusOK {
		t.Fatalf("photo page %s: %d %s", album.PhotosURL, res.Code, res.Body.String())
	}
	var page struct {
		Photos []galleryPhoto `json:"photos"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page.Photos
}

func TestGalleryLocalAlbumsAndSecurity(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	root := t.TempDir()
	api.GalleryDir = root
	album := filepath.Join(root, "Familienurlaub")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	original := writeColoringTestPNG(t, filepath.Join(album, "Bild-01.png"))
	if err := os.WriteFile(filepath.Join(album, "notes.txt"), []byte("not a photo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.png"), original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "secret.png"), filepath.Join(album, "outside.png")); err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	get := func(uri string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, uri, nil))
		return r
	}
	res := get("/api/gallery/albums")
	if res.Code != 200 {
		t.Fatalf("albums: %d %s", res.Code, res.Body.String())
	}
	var payload struct {
		Albums []galleryAlbum `json:"albums"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Albums) != 1 || payload.Albums[0].Name != "Familienurlaub" || payload.Albums[0].Count != 1 {
		t.Fatalf("bad albums: %#v", payload.Albums)
	}
	photos := galleryFirstPage(t, get, payload.Albums[0])
	if len(photos) != 1 {
		t.Fatalf("symlinks and non-images must not be listed: %#v", photos)
	}
	photo := photos[0]
	if !strings.Contains(photo.URL, "/api/gallery/image/local/Familienurlaub/Bild-01.png") {
		t.Fatalf("wrong photo URL %q", photo.URL)
	}
	served := get(photo.URL)
	if served.Code != 200 || string(served.Body.Bytes()) != string(original) {
		t.Fatalf("photo not served correctly: %d", served.Code)
	}
	for _, path := range []string{
		"/api/gallery/image/local/Familienurlaub/outside.png",
		"/api/gallery/image/local/Familienurlaub/notes.txt",
		"/api/gallery/image/local/Familienurlaub/.secret.png",
		"/api/gallery/image/local/../secret.png",
		"/api/gallery/image/nas-unconfigured/Familienurlaub/Bild-01.png",
		"/api/gallery/image/fallback/" + gallerySelectedKey("../") + "/secret.png",
		"/api/gallery/album/local/..",
		"/api/gallery/album/nas-unconfigured/Familienurlaub",
	} {
		if resp := get(path); resp.Code == 200 {
			t.Errorf("insecure image URL accepted: %s", path)
		}
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if get("/api/gallery/albums").Code != 404 {
		t.Error("disabled gallery still listing albums")
	}
	if get(photo.URL).Code != 404 {
		t.Error("disabled gallery still serving photos")
	}
}

func TestGalleryHomeLauncherServiceToggle(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "albums", Labels: map[string]string{"de": "Familie"},
		Rows: []store.Row{{ID: "gallery", Provider: "gallery"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	item := home.Categories[0].Rows[0].Items
	if len(item) != 1 || item[0].Kind != "gallery-app" || !item[0].OfflineAvailable {
		t.Fatalf("bad launcher: %#v", item)
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Services.Gallery.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if items := api.Home().Categories[0].Rows[0].Items; len(items) != 0 {
		t.Fatalf("disabled launcher: %#v", items)
	}
}

func TestGallerySlideshowIntervalDefaultAndRange(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	api.GalleryDir = t.TempDir()
	handler := api.Handler()
	readInterval := func() int {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("gallery API: %d %s", response.Code, response.Body.String())
		}
		var data struct {
			Interval int `json:"slideshow_interval_seconds"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Interval
	}
	if got := readInterval(); got != 10 {
		t.Fatalf("default slideshow interval = %d, want 10", got)
	}
	for _, seconds := range []int{5, 9, 60} {
		settings, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.Services.Gallery.SlideshowIntervalSeconds = seconds
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatalf("save valid %d: %v", seconds, err)
		}
		if got := readInterval(); got != seconds {
			t.Fatalf("API interval = %d, want %d", got, seconds)
		}
	}
	for _, seconds := range []int{-1, 4, 61, 120} {
		settings, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.Services.Gallery.SlideshowIntervalSeconds = seconds
		if err := db.SaveBoxSettings(settings); err == nil {
			t.Errorf("accepted invalid slideshow interval %d", seconds)
		}
	}
	if got := readInterval(); got != 60 {
		t.Fatalf("invalid save changed interval: got %d", got)
	}
}

func TestGallerySlideshowMotionDefaultAndValidation(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	api.GalleryDir = t.TempDir()
	requestMotion := func() string {
		response := httptest.NewRecorder()
		api.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("gallery API returned %d: %s", response.Code, response.Body.String())
		}
		var data struct {
			Motion string `json:"slideshow_motion"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Motion
	}
	if got := requestMotion(); got != "subtle" {
		t.Fatalf("default motion = %q, want subtle", got)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.SlideshowMotion = "off"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := requestMotion(); got != "off" {
		t.Fatalf("configured motion = %q, want off", got)
	}
	settings.Services.Gallery.SlideshowMotion = "invalid"
	if err := db.SaveBoxSettings(settings); err == nil {
		t.Fatal("invalid motion accepted")
	}
}

func TestGalleryPortraitZoomSettings(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	api.GalleryDir = t.TempDir()
	getZoom := func() string {
		r := httptest.NewRecorder()
		api.Handler().ServeHTTP(r, httptest.NewRequest("GET", "/api/gallery/albums", nil))
		if r.Code != http.StatusOK {
			t.Fatalf("gallery API: %d", r.Code)
		}
		var result struct {
			Zoom string `json:"portrait_zoom"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Zoom
	}
	if got := getZoom(); got != "medium" {
		t.Fatalf("default portrait zoom = %q", got)
	}
	for _, value := range []string{"off", "strong", "medium"} {
		settings, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.Services.Gallery.PortraitZoom = value
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatalf("saving %s: %v", value, err)
		}
		if got := getZoom(); got != value {
			t.Fatalf("portrait zoom = %q, want %q", got, value)
		}
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.PortraitZoom = "2x"
	if err := db.SaveBoxSettings(settings); err == nil {
		t.Fatal("invalid portrait zoom allowed")
	}
}

func TestGallerySelectedNASFolderIsSingleAlbum(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "Bilder", "Urlaub")
	if err := os.MkdirAll(filepath.Join(base, "Unterordner"), 0700); err != nil {
		t.Fatal(err)
	}
	writeColoringTestPNG(t, filepath.Join(base, "Foto-01.png"))
	writeColoringTestPNG(t, filepath.Join(base, "Unterordner", "Versteckt.png"))
	if err := os.Symlink(filepath.Join(base, "Foto-01.png"), filepath.Join(base, "Link.png")); err != nil {
		t.Fatal(err)
	}
	key := gallerySelectedKey("Bilder/Urlaub")
	albums := galleryScan(gallerySource{ID: "nas-home", Name: "Home NAS", Root: base, Direct: true, AlbumKey: key, AlbumName: "Urlaub"})
	if len(albums) != 1 || albums[0].ID != key || albums[0].Name != "Urlaub" || albums[0].Count != 1 {
		t.Fatalf("unexpected selected NAS gallery %#v", albums)
	}
	if !strings.Contains(albums[0].Cover, "/api/gallery/image/nas-home/"+key+"/Foto-01.png") ||
		albums[0].PhotosURL != "/api/gallery/album/nas-home/"+key {
		t.Fatalf("bad selected folder URLs %#v", albums[0])
	}
	if key == gallerySelectedKey("Bilder") || key == gallerySelectedKey("") {
		t.Fatal("selected gallery folder identity collision")
	}
}

func TestGalleryLocalFolderPickerBrowseAndImageServing(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	music := t.TempDir()
	api.MusicDir = music
	api.GalleryDir = filepath.Join(music, "Fotos")
	previous := filepath.Join(music, "Fotos", "Alt")
	selected := filepath.Join(music, "Andere Bilder", "Urlaub")
	for _, dir := range []string{previous, selected, filepath.Join(music, "Andere Bilder", "Kinder")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	original := writeColoringTestPNG(t, filepath.Join(previous, "Alt.png"))
	writeColoringTestPNG(t, filepath.Join(selected, "Bild.jpg"))
	// A JPG extension suffices for selection and URL routing; actual PNG bytes
	// are only inspected by the test viewer if it loads the data.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(music, "Geheim")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(music, "Andere Bilder", "Extern")); err != nil {
		t.Fatal(err)
	}
	h := api.Handler()
	get := func(uri string) *httptest.ResponseRecorder {
		// The touch display reads the gallery over loopback.
		r := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, uri, nil)
		request.RemoteAddr = "127.0.0.1:40000"
		h.ServeHTTP(r, request)
		return r
	}
	var before struct {
		Albums []galleryAlbum `json:"albums"`
	}
	if err := json.Unmarshal(get("/api/gallery/albums").Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if len(before.Albums) != 1 || before.Albums[0].Name != "Alt" {
		t.Fatalf("legacy photos must remain before selection: %#v", before.Albums)
	}
	if response := get("/api/admin/gallery/local-folders"); response.Code == http.StatusOK {
		t.Fatal("file browsing was available without admin authentication")
	}
	cookie := adminSessionForTest(t, h)
	authGet := func(uri string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, uri, nil)
		request.AddCookie(cookie)
		h.ServeHTTP(r, request)
		return r
	}
	root := authGet("/api/admin/gallery/local-folders?path=")
	if root.Code != 200 {
		t.Fatalf("local browse: %d %s", root.Code, root.Body.String())
	}
	var listing struct {
		Directories []galleryFolderEntry `json:"directories"`
	}
	if err := json.Unmarshal(root.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Directories) != 2 {
		t.Fatalf("local browser exposed symlink or missed directory: %#v", listing.Directories)
	}
	for _, bad := range []string{"../", "%2e%2e%2fetc", "Geheim", "Andere%20Bilder%2FExtern"} {
		if got := authGet("/api/admin/gallery/local-folders?path=" + bad); got.Code == 200 {
			t.Errorf("unsafe browse returned 200: %s", bad)
		}
	}
	path := "/api/admin/gallery/local-folders"
	for _, jsonBody := range []string{
		`{"paths":["../etc"]}`, `{"paths":["Andere Bilder/Extern"]}`,
		`{"paths":["Fotos/.private"]}`, `{"paths":["missing"]}`,
	} {
		if resp := ttsRequest(t, h, http.MethodPut, path, jsonBody, cookie); resp.Code == 200 {
			t.Errorf("unsafe folder selection succeeded: %s", jsonBody)
		}
	}
	chosen := `{"paths":["Andere Bilder/Urlaub"]}`
	resp := ttsRequest(t, h, http.MethodPut, path, chosen, cookie)
	if resp.Code != 200 {
		t.Fatalf("save: %d %s", resp.Code, resp.Body.String())
	}
	var albums struct {
		Albums []galleryAlbum `json:"albums"`
	}
	res := get("/api/gallery/albums")
	if err := json.Unmarshal(res.Body.Bytes(), &albums); err != nil {
		t.Fatal(err)
	}
	if len(albums.Albums) != 1 || albums.Albums[0].Name != "Urlaub" ||
		albums.Albums[0].ID != gallerySelectedKey("Andere Bilder/Urlaub") ||
		albums.Albums[0].Count != 1 {
		t.Fatalf("selected folder gallery failed: %#v", albums.Albums)
	}
	if got := get(galleryFirstPage(t, get, albums.Albums[0])[0].URL); got.Code != 200 {
		t.Fatalf("selected photo not accessible: %d", got.Code)
	}
	if got := get("/api/gallery/image/local/Alt/Alt.png"); got.Code == 200 {
		t.Fatal("legacy album remains exposed after selection")
	}
	if len(original) == 0 {
		t.Fatal("empty test photo")
	}
	if resp := ttsRequest(t, h, http.MethodPut, path, `{"paths":[]}`, cookie); resp.Code != 200 {
		t.Fatalf("empty gallery selection rejected: %d", resp.Code)
	}
	if res := get("/api/gallery/albums"); strings.Contains(res.Body.String(), `"Alt"`) {
		t.Fatal("empty explicit selection unexpectedly enabled legacy local albums")
	}
}

// The recursive option is opt-in and must never read symlinked directories,
// .nomedia folders, traversal paths or anything outside a chosen root.
func TestGalleryRecursiveSelectionAndServingBoundedByAlbum(t *testing.T) {
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	root := t.TempDir()
	api.GalleryDir = root
	album := filepath.Join(root, "Familie")
	nested := filepath.Join(album, "2026", "Sommer")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(album, "privat"), 0700); err != nil {
		t.Fatal(err)
	}
	writeColoringTestPNG(t, filepath.Join(album, "start.png"))
	nestedBytes := writeColoringTestPNG(t, filepath.Join(nested, "urlaub.png"))
	writeColoringTestPNG(t, filepath.Join(album, "privat", "versteckt.png"))
	if err := os.WriteFile(filepath.Join(album, "privat", ".nomedia"), []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	outsider := filepath.Join(t.TempDir(), "secret")
	if err := os.MkdirAll(outsider, 0700); err != nil {
		t.Fatal(err)
	}
	writeColoringTestPNG(t, filepath.Join(outsider, "geheim.png"))
	if err := os.Symlink(outsider, filepath.Join(album, "verknuepfung")); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		api.Handler().ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
		return out
	}
	readAlbum := func() galleryAlbum {
		response := get("/api/gallery/albums")
		if response.Code != 200 {
			t.Fatalf("album list %d: %s", response.Code, response.Body.String())
		}
		var data struct {
			Albums []galleryAlbum `json:"albums"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Albums) != 1 {
			t.Fatalf("expected one selected root album: %#v", data.Albums)
		}
		return data.Albums[0]
	}
	initial := readAlbum()
	if initial.Count != 1 {
		t.Fatalf("legacy nonrecursive mode must remain unchanged: %#v", initial)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.SlideshowIncludeSubdirs = true
	settings.Services.Gallery.SlideshowFadeTenths = 23
	settings.Services.Gallery.SlideshowFadeConfigured = true
	settings.Services.Gallery.SlideshowShuffle = "album"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	selected := readAlbum()
	if selected.Count != 2 {
		t.Fatalf("recursion must include only safe photos, got %#v", selected)
	}
	photos := galleryFirstPage(t, get, selected)
	if len(photos) != 2 {
		t.Fatalf("wrong recursive page: %#v", photos)
	}
	var child galleryPhoto
	for _, photo := range photos {
		if strings.Contains(photo.URL, "urlaub.png") {
			child = photo
		}
	}
	if child.URL == "" || !strings.Contains(child.URL, "subdir=2026%2FSommer") {
		t.Fatalf("nested image URL lacks safe path: %#v", photos)
	}
	result := get(child.URL)
	if result.Code != 200 || string(result.Body.Bytes()) != string(nestedBytes) {
		t.Fatalf("nested image inaccessible: %d", result.Code)
	}
	for _, unsafe := range []string{
		"/api/gallery/image/local/Familie/geheim.png?subdir=..",
		"/api/gallery/image/local/Familie/geheim.png?subdir=../secret",
		"/api/gallery/image/local/Familie/geheim.png?subdir=verknuepfung",
		"/api/gallery/image/local/Familie/versteckt.png?subdir=privat",
	} {
		if got := get(unsafe); got.Code == 200 {
			t.Errorf("served unsafe path %q", unsafe)
		}
	}
}

func TestGalleryHelpersRejectTraversalWithoutHTTPGuard(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "private.jpg"), []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	sources := []gallerySource{{ID: "local", Root: root}}
	for _, album := range []string{"..", "../" + filepath.Base(outside), "escape"} {
		if _, ok := galleryAlbumDir(sources, "local", album); ok {
			t.Errorf("accepted album: %q", album)
		}
	}
	for _, name := range []string{"../" + filepath.Base(outside) + "/private.jpg", "escape/private.jpg"} {
		if _, ok := galleryImageURL("local", "album", root, name); ok {
			t.Errorf("accepted image: %q", name)
		}
	}
	if _, ok := galleryNestedURL("local", "album", root, galleryNestedPhoto{subdir: "escape", name: "private.jpg"}); ok {
		t.Fatal("accepted nested symlink")
	}
}
