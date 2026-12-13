package audiobookshelf

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestOriginAndAddress(t *testing.T) {
	for _, s := range []string{"file:///etc/passwd", "http://user:pass@box.local", "http://box.local/api", "https://box.local?a=x", "https://box.local/#x"} {
		if _, e := validateOrigin(s); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{"127.0.0.1", "169.254.169.254", "::1", "0.0.0.0", "100.100.100.200", "::ffff:127.0.0.1"} {
		if allowedAddress(netip.MustParseAddr(s), false) {
			t.Errorf("accepted %s", s)
		}
	}
	if !allowedAddress(netip.MustParseAddr("192.168.1.1"), true) || allowedAddress(netip.MustParseAddr("8.8.8.8"), true) {
		t.Fatal("LAN policy")
	}
	if _, e := New(context.Background(), "http://127.0.0.1", "secret", true); e == nil {
		t.Fatal("loopback accepted")
	}
}
func TestClientFixedEndpointsAndRedaction(t *testing.T) {
	var paths []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer secret" || strings.Contains(r.URL.String(), "secret") {
			t.Error("wrong token transport")
		}
		switch r.URL.Path {
		case "/api/libraries":
			w.Write([]byte(`{"libraries":[{"id":"lib","name":"Books","mediaType":"book"},{"id":"pod","name":"Pod","mediaType":"podcast"}]}`))
		case "/api/libraries/lib/items":
			w.Write([]byte(`{"total":1,"results":[{"id":"book","libraryId":"lib","mediaType":"book","path":"/private/path","media":{"metadata":{"title":"Title"}}}]}`))
		default:
			http.Redirect(w, r, "http://example.invalid", 302)
		}
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	// Test-only transport bypasses the production loopback policy.
	h := s.Client()
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &Client{base: u, token: "secret", http: h}
	libs, e := c.Libraries(context.Background())
	if e != nil || len(libs) != 1 {
		t.Fatal(libs, e)
	}
	page, e := c.Books(context.Background(), "lib", 0)
	if e != nil || len(page.Books) != 1 || page.Books[0].ID != "book" {
		t.Fatal(page, e)
	}
	if _, e = c.Books(context.Background(), "../x", 0); e == nil {
		t.Fatal("path accepted")
	}
	if _, e = c.get(context.Background(), "/redirect", nil); e == nil {
		t.Fatal("redirect accepted")
	}
	if len(paths) != 3 {
		t.Fatal(paths)
	}
}
func TestBookPlanAndDownloadRejectsForeignPaths(t *testing.T) {
	audio := []byte("ID3abcdefghijklm")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/items/book":
			w.Write([]byte(`{"id":"book","libraryId":"lib","mediaType":"book","media":{"metadata":{"title":"Title"},"audioFiles":[{"ino":"123","index":1,"metadata":{"ext":".mp3","filename":"../../secret.mp3","size":16}}]}}`))
		case "/api/items/book/file/123/download":
			w.Write(audio)
		default:
			http.Error(w, "bad", 404)
		}
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	c := &Client{base: u, token: "secret", http: s.Client()}
	p, e := c.Plan(context.Background(), "lib", "book")
	if e != nil || len(p.Tracks) != 1 || p.Size != 16 {
		t.Fatal(p, e)
	}
	if _, e = c.Plan(context.Background(), "different", "book"); e == nil {
		t.Fatal("wrong library accepted")
	}
	if e = c.Download(context.Background(), "book", p.Tracks[0], io.Discard); e != nil {
		t.Fatal(e)
	}
	track := p.Tracks[0]
	track.Ino = "../secret"
	if e = c.Download(context.Background(), "book", track, io.Discard); e == nil {
		t.Fatal("unsafe path accepted")
	}
	track = p.Tracks[0]
	track.Size = 15
	if e = c.Download(context.Background(), "book", track, io.Discard); e == nil {
		t.Fatal("wrong size accepted")
	}
}

func TestDownloadCoverBoundedAndAuthenticated(t *testing.T) {
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 20, 30))); err != nil {
		t.Fatal(err)
	}
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/items/book/cover" || r.URL.Query().Get("format") != "jpeg" || r.URL.Query().Get("width") != "600" || r.Header.Get("Authorization") != "Bearer secret" || strings.Contains(r.URL.String(), "secret") {
			t.Error("wrong cover request")
		}
		switch mode {
		case "valid":
			w.Write(cover.Bytes())
		case "large":
			w.Header().Set("Content-Length", "5000000")
			w.Write(cover.Bytes())
		case "html":
			w.Write([]byte("<html>not an image</html>"))
		case "redirect":
			http.Redirect(w, r, "/other", 302)
		case "encoding":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(cover.Bytes())
		default:
			http.Error(w, "missing", 404)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	h := srv.Client()
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &Client{base: u, token: "secret", http: h}
	mode = "valid"
	var out bytes.Buffer
	if err := c.DownloadCover(context.Background(), "book", &out); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(&out)
	if err != nil || img.Bounds().Dx() != 20 || img.Bounds().Dy() != 30 {
		t.Fatal("cover reencode", err)
	}
	for _, modeName := range []string{"large", "html", "redirect", "encoding", "missing"} {
		mode = modeName
		out.Reset()
		if err := c.DownloadCover(context.Background(), "book", &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted invalid cover", modeName, err)
		}
	}
	if err := c.DownloadCover(context.Background(), "../bad", io.Discard); err == nil {
		t.Fatal("invalid id accepted")
	}
}

func TestImportKeyStableAndScoped(t *testing.T) {
	a, _ := url.Parse("https://BOOKS.example")
	b, _ := url.Parse("https://books.example:443")
	c := &Client{base: a, token: "secret"}
	p := Plan{ID: "book", LibraryID: "library", Title: "Original"}
	key, err := c.ImportKey(p)
	if err != nil || len(key) != 32 {
		t.Fatal(key, err)
	}
	p.Title = "Renamed"
	c.base = b
	c.token = "new-token"
	if got, _ := c.ImportKey(p); got != key {
		t.Fatal("unstable key", got)
	}
	p.LibraryID = "other"
	if got, _ := c.ImportKey(p); got == key {
		t.Fatal("library collision")
	}
	p.LibraryID = "library"
	p.ID = "other"
	if got, _ := c.ImportKey(p); got == key {
		t.Fatal("book collision")
	}
	p.ID = "../bad"
	if _, err := c.ImportKey(p); err == nil {
		t.Fatal("invalid ID accepted")
	}
}

func TestDownloadRespectsProviderDownloadPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/items/book/file/123/download" {
			t.Error("must not bypass download endpoint")
		}
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing auth")
		}
		http.Error(w, "download denied", 403)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c := &Client{base: u, token: "secret", http: srv.Client()}
	var dst bytes.Buffer
	err := c.Download(context.Background(), "book", Track{Ino: "123", Ext: ".mp3", Size: 16}, &dst)
	if err == nil || dst.Len() != 0 {
		t.Fatal("download permission ignored")
	}
}
