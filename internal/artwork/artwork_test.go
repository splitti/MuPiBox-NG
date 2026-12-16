package artwork

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFetchDownloadsAndCaches(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fake-png-bytes"))
	}))
	defer srv.Close()

	c := New(t.TempDir())
	c.Client = srv.Client()
	path, err := c.Fetch(context.Background(), "spotify:album:abc", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, ".png") {
		t.Fatalf("expected a .png cache file, got %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "fake-png-bytes" {
		t.Fatalf("unexpected cached content: %q err=%v", data, err)
	}
}

func TestPutStoresAndReplacesArtworkForSameKey(t *testing.T) {
	c := New(t.TempDir())
	first, err := c.Put("radio:one", []byte("first"), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(first, ".jpg") {
		t.Fatalf("expected jpg path, got %q", first)
	}
	second, err := c.Put("radio:one", []byte("second"), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(second, ".png") {
		t.Fatalf("expected png path, got %q", second)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("expected old cached extension to be replaced, stat err=%v", err)
	}
	data, err := os.ReadFile(second)
	if err != nil || string(data) != "second" {
		t.Fatalf("unexpected replacement content %q err=%v", data, err)
	}
}

func TestFetchIsACacheHitOnSecondCall(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("cover"))
	}))
	defer srv.Close()

	c := New(t.TempDir())
	c.Client = srv.Client()
	if _, err := c.Fetch(context.Background(), "spotify:album:same", srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Fetch(context.Background(), "spotify:album:same", srv.URL); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly one download for a repeated key, got %d", hits.Load())
	}
}

func TestFetchConcurrentCallsShareOneDownload(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release // hold every request open until the test releases them together
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("cover"))
	}))
	defer srv.Close()

	c := New(t.TempDir())
	c.Client = srv.Client()
	const n = 5
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.Fetch(context.Background(), "spotify:playlist:concurrent", srv.URL)
		}(i)
	}
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("fetch %d: %v", i, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly one download shared across %d concurrent callers, got %d", n, hits.Load())
	}
}

func TestFetchDownloadFailureLeavesNoCacheEntry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(dir)
	c.Client = srv.Client()
	if _, err := c.Fetch(context.Background(), "spotify:album:broken", srv.URL); err == nil {
		t.Fatal("expected an error for a 500 response")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Fatalf("expected no leftover cache/tmp file after a failed download, found %q", e.Name())
	}
}

func TestFetchOversizedResponseIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		buf := make([]byte, maxDownloadBytes+1024)
		_, _ = w.Write(buf)
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(dir)
	c.Client = srv.Client()
	if _, err := c.Fetch(context.Background(), "spotify:album:huge", srv.URL); err == nil {
		t.Fatal("expected an error for an oversized response")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, m := range matches {
		if !strings.Contains(m, ".tmp-") {
			t.Fatalf("expected no final cache file for an oversized/rejected download, found %q", m)
		}
	}
}

func TestExtensionForContentType(t *testing.T) {
	cases := map[string]string{
		"image/png":                 ".png",
		"image/webp":                ".webp",
		"image/gif":                 ".gif",
		"image/jpeg":                ".jpg",
		"image/jpeg; charset=utf-8": ".jpg",
		"":                          ".jpg",
		"text/html":                 ".jpg",
	}
	for in, want := range cases {
		if got := extensionForContentType(in); got != want {
			t.Fatalf("extensionForContentType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFetchRejectsEmptyKeyOrURL(t *testing.T) {
	c := New(t.TempDir())
	if _, err := c.Fetch(context.Background(), "", "http://example.invalid"); err == nil {
		t.Fatal("expected an error for an empty key")
	}
	if _, err := c.Fetch(context.Background(), "k", ""); err == nil {
		t.Fatal("expected an error for an empty url")
	}
}

func TestFetchDistinctKeysGetDistinctFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprintf(w, "cover-%s", r.URL.Query().Get("id"))
	}))
	defer srv.Close()

	c := New(t.TempDir())
	c.Client = srv.Client()
	p1, err := c.Fetch(context.Background(), "spotify:album:1", srv.URL+"?id=1")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := c.Fetch(context.Background(), "spotify:album:2", srv.URL+"?id=2")
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatalf("expected distinct cache files for distinct keys, got %q for both", p1)
	}
}

func TestDeleteRemovesAllCachedExtensionsAndIsIdempotent(t *testing.T) {
	c := New(t.TempDir())
	first, err := c.Put("user:local:album", []byte("first"), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("user:local:album"); err != nil {
		t.Fatal(err)
	}
	if got := c.CachedPath("user:local:album"); got != "" {
		t.Fatalf("deleted key still resolves to %q", got)
	}
	if err := c.Delete("user:local:album"); err != nil {
		t.Fatalf("second delete should be idempotent: %v", err)
	}
}

func TestCachedPathFindsEveryStoredExtensionButNoTempFile(t *testing.T) {
	c := New(t.TempDir())
	for _, contentType := range []string{"image/gif", "image/jpeg", "image/png", "image/webp", "application/octet-stream"} {
		key := "test:" + contentType
		stored, err := c.Put(key, []byte("img"), contentType)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.CachedPath(key); got != stored {
			t.Fatalf("%s: CachedPath=%q, stored %q", contentType, got, stored)
		}
	}
	// Every extension Put can write must be one existingPath looks for.
	for _, contentType := range []string{"image/gif", "image/jpeg", "image/png", "image/webp", "text/plain", ""} {
		ext := extensionForContentType(contentType)
		found := false
		for _, known := range cachedExtensions {
			found = found || known == ext
		}
		if !found {
			t.Fatalf("extension %q for %q is missing from cachedExtensions", ext, contentType)
		}
	}
	// A half-written download is not a cache entry.
	partial := filepath.Join(c.Dir, cacheKeyHash("test:partial")+".tmp-123")
	if err := os.WriteFile(partial, []byte("half"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := c.CachedPath("test:partial"); got != "" {
		t.Fatalf("CachedPath returned an in-flight temp file: %q", got)
	}
}

func TestCachedPathKeepsGlobOrderForDuplicateExtensions(t *testing.T) {
	c := New(t.TempDir())
	base := filepath.Join(c.Dir, cacheKeyHash("test:dup"))
	for _, ext := range []string{".webp", ".png", ".jpg"} {
		if err := os.WriteFile(base+ext, []byte("img"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.CachedPath("test:dup"); got != base+".jpg" {
		t.Fatalf("CachedPath=%q, want the lexically first match %q", got, base+".jpg")
	}
}

func TestGenerationChangesOnPutDownloadAndDelete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg"))
	}))
	defer srv.Close()
	c := New(t.TempDir())
	c.Client = srv.Client()
	last := c.Generation()
	step := func(name string, fn func() error) {
		t.Helper()
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if now := c.Generation(); now == last {
			t.Fatalf("%s did not change the generation", name)
		} else {
			last = now
		}
	}
	step("Put", func() error { _, err := c.Put("k1", []byte("img"), "image/png"); return err })
	step("Fetch", func() error { _, err := c.Fetch(context.Background(), "k2", srv.URL); return err })
	step("Delete", func() error { return c.Delete("k1") })
	if _, err := c.Fetch(context.Background(), "k2", srv.URL); err != nil {
		t.Fatal(err)
	}
	if c.Generation() != last {
		t.Fatal("a cache hit changed the generation")
	}
}

func TestDefaultCacheRejectsLoopbackEvenWithoutCallerValidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("image"))
	}))
	defer srv.Close()
	c := New(t.TempDir())
	if _, err := c.Fetch(context.Background(), "private", srv.URL); err == nil || hits.Load() != 0 {
		t.Fatal("default client reached a prohibited local address")
	}
}
