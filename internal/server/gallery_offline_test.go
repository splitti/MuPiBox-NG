package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestGalleryKeepsPhotosForWhenTheServerIsAway(t *testing.T) {
	old, pause := nextcloudPlainAllowed, galleryOfflinePause
	nextcloudPlainAllowed, galleryOfflinePause = func(netip.Addr) bool { return true }, 0
	t.Cleanup(func() { nextcloudPlainAllowed, galleryOfflinePause = old, pause })

	hash := func(i int) string { return fmt.Sprintf("%040d", i) }
	picture := append(append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{7}, 100_000)...), 0xff, 0xd9)
	var down, broken atomic.Bool
	var pictures, count atomic.Int32
	count.Store(5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/t/"):
			pictures.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			if broken.Load() {
				_, _ = w.Write(picture[:50_000])
				return
			}
			_, _ = w.Write(picture)
		case r.URL.Path == "/api/v1/albums":
			_, _ = fmt.Fprintf(w, `[{"UID":"%s","Title":"Sommer","PhotoCount":5,"Thumb":"%s"}]`, ppAlbum, hash(1))
		case r.URL.Path == "/api/v1/config":
			_, _ = io.WriteString(w, `{"previewToken":"tok"}`)
		case r.URL.Path == "/api/v1/photos":
			items := []string{}
			for i := 1; i <= int(count.Load()); i++ {
				items = append(items, fmt.Sprintf(`{"UID":"p%d","Type":"image","Hash":"%s"}`, i, hash(i)))
			}
			w.Header().Set("X-Count", fmt.Sprint(len(items)))
			_, _ = io.WriteString(w, "["+strings.Join(items, ",")+"]")
		}
	}))
	defer server.Close()

	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), NASIndexDir: t.TempDir()}
	mux := http.NewServeMux()
	a.registerGalleryRoutes(mux)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	albums := func() (list []galleryAlbum, warnings []string) {
		t.Helper()
		var answer struct {
			Albums   []galleryAlbum
			Warnings []string
		}
		if w := call("GET", "/api/gallery/albums", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &answer) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return answer.Albums, answer.Warnings
	}
	pageOf := func(album galleryAlbum, query string) (photos []galleryPhoto, more bool) {
		t.Helper()
		var answer struct {
			Photos  []galleryPhoto
			HasMore bool `json:"has_more"`
		}
		if w := call("GET", album.PhotosURL+query, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &answer) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return answer.Photos, answer.HasMore
	}
	idle := func() {
		t.Helper()
		for range 500 {
			a.gallery.offline.mu.Lock()
			running := a.gallery.offline.running
			a.gallery.offline.mu.Unlock()
			if !running {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the run does not end")
	}
	files := func() int { _, n := galleryFolderSize(a.galleryOfflineDir()); return n }

	settings, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.Enabled = true
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	// Albums can be chosen once the server is known.
	for range 2 {
		if err := a.savePhotoprism(context.Background(), photoprismInput{Enabled: true, URL: server.URL, Password: "app-secret", Albums: []string{ppAlbum}}); err != nil {
			t.Fatal(err)
		}
	}
	away := func(yes bool) {
		down.Store(yes)
		a.gallery.photoprism.mu.Lock()
		a.gallery.photoprism.failure = nil // no waiting before the next try
		a.gallery.photoprism.mu.Unlock()
	}

	// Off by default: nothing is copied, and without the server nothing is shown.
	if list, _ := albums(); len(list) != 1 || files() != 0 {
		t.Fatal(list, files())
	}
	away(true)
	if list, warnings := albums(); len(list) != 0 || len(warnings) != 1 {
		t.Fatal(list, warnings)
	}
	away(false)
	if w := call("PUT", "/api/admin/gallery/offline", `{"mb":123}`); w.Code != 409 && w.Code != 400 {
		t.Fatal(w.Code)
	}
	passwordHash, err := hashAdminPassword("a-long-test-password-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveAdminPasswordHash(passwordHash); err != nil {
		t.Fatal(err)
	}
	if w := call("PUT", "/api/admin/gallery/offline", `{"mb":123}`); w.Code != 400 {
		t.Fatal(w.Code)
	}

	// A transfer that broke off is no picture.
	broken.Store(true)
	if w := call("PUT", "/api/admin/gallery/offline", `{"mb":250}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	idle()
	if files() != 0 {
		t.Fatal("half pictures are kept:", files())
	}
	broken.Store(false)
	call("PUT", "/api/admin/gallery/offline", `{"mb":250}`)
	idle()
	if files() != 6 { // five and the cover
		t.Fatal("kept:", files(), call("GET", "/api/admin/gallery/offline", "").Body)
	}

	// The copies are used at once and need the signature all the same.
	list, _ := albums()
	photos, _ := pageOf(list[0], "")
	before := pictures.Load()
	if w := call("GET", photos[0].URL, ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), picture) || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(w.Code, w.Header())
	}
	if pictures.Load() != before {
		t.Fatal("the copy is not used")
	}
	if w := call("GET", strings.Replace(photos[0].URL, "sig=", "sig=0", 1), ""); w.Code != 404 {
		t.Fatal("forged address:", w.Code)
	}

	away(true)
	list, warnings := albums()
	if len(list) != 1 || list[0].Count != 5 || len(warnings) != 1 {
		t.Fatal(list, warnings)
	}
	first, more := pageOf(list[0], "?size=2")
	last, end := pageOf(list[0], "?size=2&page=3")
	if len(first) != 2 || !more || len(last) != 1 || end || last[0].URL != photos[4].URL {
		t.Fatal(first, more, last, end)
	}
	for _, address := range []string{first[0].URL, list[0].Cover} {
		if w := call("GET", address, ""); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	// A run without the server leaves the copies alone.
	a.galleryOfflineRun(250<<20, a.gallery.offline.round)
	if files() != 6 {
		t.Fatal("copies lost:", files())
	}

	// Pictures that left the album go, and the size counts.
	away(false)
	count.Store(3)
	a.galleryOfflineRun(250<<20, a.gallery.offline.round)
	if files() != 4 {
		t.Fatal("removed pictures stay:", files())
	}
	count.Store(5)
	a.galleryOfflineRun(350_000, a.gallery.offline.round)
	if files() != 3 {
		t.Fatal("too much kept:", files())
	}
	a.galleryOfflineRun(250<<20, a.gallery.offline.round-1)
	if files() != 3 {
		t.Fatal("a run of an older setting went on")
	}

	// An album that is no longer chosen is gone at once, also from the copies.
	album := list[0]
	cfg, _ := a.photoprismActive()
	cfg.Albums = []string{"bs1234567890abcd"}
	if err := a.Store.SaveGalleryPhotoprism(cfg); err != nil {
		t.Fatal(err)
	}
	away(true)
	if list, _ := albums(); len(list) != 0 {
		t.Fatal(list)
	}
	if w := call("GET", album.PhotosURL, ""); w.Code == 200 {
		t.Fatal(w.Body)
	}
	if w := call("GET", photos[0].URL, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	idle()
	if w := call("PUT", "/api/admin/gallery/offline", `{"mb":0}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(a.NASIndexDir, "gallery-offline")); !os.IsNotExist(err) {
		t.Fatal("switching off keeps the copies:", err)
	}
}

func TestGalleryKeptPathTakesOnlyKnownSources(t *testing.T) {
	a := &API{NASIndexDir: "/data"}
	for _, id := range galleryOnlineIDs {
		u, err := url.Parse("/api/gallery/" + id + "/image/..%2F..%2Fetc/x?sig=1")
		if err != nil {
			t.Fatal(err)
		}
		folder, name := a.galleryKeptPath(u)
		if filepath.Dir(folder) != "/data/gallery-offline/"+id || len(filepath.Base(folder)) != 32 || len(name) != 32 {
			t.Errorf("%s: folder %q, name %q", id, folder, name)
		}
	}
	for _, address := range []string{"/api/gallery/../image/a/b", "/api/gallery/%2e%2e/image/a/b", "/api/gallery/other/image/a/b", "/api/gallery//image/a/b", "/api/gallery/immich/image", "/etc/passwd"} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if folder, name := a.galleryKeptPath(u); folder != "" || name != "" {
			t.Errorf("%s: folder %q, name %q", address, folder, name)
		}
	}
}
