package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func videoRuntime(t *testing.T, installed bool) {
	old := galleryVideoInstalled
	galleryVideoInstalled = func() bool { return installed }
	t.Cleanup(func() { galleryVideoInstalled = old })
}

func TestVideosNeedSwitchAndRuntime(t *testing.T) {
	for _, c := range []struct{ enabled, installed, want bool }{{false, true, false}, {true, false, false}, {true, true, true}} {
		videoRuntime(t, c.installed)
		a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
		if err := a.Store.SaveGalleryVideos(store.GalleryVideos{Enabled: c.enabled}); err != nil {
			t.Fatal(err)
		}
		if a.galleryVideos() != c.want {
			t.Fatal(c)
		}
		asked := httptest.NewRequest(http.MethodGet, "/api/gallery/albums?videos=1", nil)
		plain := httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil)
		if a.galleryWantsVideos(asked) != c.want || a.galleryWantsVideos(plain) {
			t.Fatal(c)
		}
	}
}

func TestFolderVideosAreListedButNeverACover(t *testing.T) {
	root := t.TempDir()
	album := filepath.Join(root, "Sommer")
	if err := os.Mkdir(album, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.mp4", "b.jpg"} {
		if err := os.WriteFile(filepath.Join(album, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	source := gallerySource{ID: "local", Name: "Lokal", Root: root}
	for _, recursive := range []bool{false, true} {
		source.Videos = false
		if got := galleryScanWithSubdirs(source, recursive); got[0].Count != 1 {
			t.Fatal(recursive, got)
		}
		source.Videos = true
		got := galleryScanWithSubdirs(source, recursive)
		if got[0].Count != 2 || !strings.Contains(got[0].Cover, "b.jpg") {
			t.Fatal(recursive, got)
		}
	}
}

// Ranges and long answers get through; anything but a video does not.
func TestStreamGalleryVideo(t *testing.T) {
	old := galleryVideoHeaderTimeout
	galleryVideoHeaderTimeout = 200 * time.Millisecond
	t.Cleanup(func() { galleryVideoHeaderTimeout = old })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/range":
			if r.Header.Get("Range") != "bytes=2-" {
				t.Error("range", r.Header.Get("Range"))
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", "bytes 2-5/6")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "cdef")
		case "/slow": // longer than the wait for an answer
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, "ab")
			w.(http.Flusher).Flush()
			time.Sleep(500 * time.Millisecond)
			_, _ = io.WriteString(w, "cd")
		case "/hang":
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		case "/elsewhere":
			http.Redirect(w, r, "/range", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "text/html")
		}
	}))
	defer server.Close()
	get := func(path string) *httptest.ResponseRecorder {
		request, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		in := httptest.NewRequest(http.MethodGet, "/", nil)
		if path == "/range" {
			in.Header.Set("Range", "bytes=2-")
		}
		w := httptest.NewRecorder()
		streamGalleryVideo(w, in, request, http.DefaultTransport)
		return w
	}
	if w := get("/range"); w.Code != 206 || w.Body.String() != "cdef" || w.Header().Get("Content-Range") != "bytes 2-5/6" {
		t.Fatal(w.Code, w.Body)
	}
	if w := get("/slow"); w.Code != 200 || w.Body.String() != "abcd" {
		t.Fatal(w.Code, w.Body)
	}
	for _, path := range []string{"/hang", "/elsewhere", "/page"} {
		if w := get(path); w.Code != 502 {
			t.Fatal(path, w.Code)
		}
	}
}

// Installed a moment after a "not yet": gallery requests keep the old answer
// for a while, the admin page does not.
func TestAdminSeesAFinishedInstallationAtOnce(t *testing.T) {
	installed := false
	old := galleryVideoInstalled
	galleryVideoInstalled = func() bool { return installed }
	t.Cleanup(func() { galleryVideoInstalled = old })
	a := &API{}
	if a.galleryVideoReady() {
		t.Fatal("not installed yet")
	}
	installed = true
	if a.galleryVideoReady() {
		t.Fatal("gallery requests must not ask dpkg each time")
	}
	if !a.galleryVideoReady(true) || !a.galleryVideoReady() {
		t.Fatal("the admin page sees the old answer")
	}
}
