package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/library"
)

func TestPluginCoverArtPermissionAndScope(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"cover-art"})
	root, other := t.TempDir(), t.TempDir()
	makeImage := func(path string, col color.RGBA) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.SetRGBA(x, y, col)
			}
		}
		if err := jpeg.Encode(f, img, nil); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(root, "private-album.jpg")
	makeImage(p, color.RGBA{220, 10, 10, 255})
	outside := filepath.Join(other, "outside.jpg")
	makeImage(outside, color.RGBA{10, 220, 10, 255})
	link := filepath.Join(root, "escape.jpg")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	api.Library = &library.Library{Root: root, Roots: []string{root, other}, Folders: []library.Folder{
		{ID: "one", Cover: "/api/cover/one", CoverPath: p},
		{ID: "duplicate", Cover: "/api/cover/duplicate", CoverPath: p},
		{ID: "nas", Source: "nas", Cover: "/api/cover/nas", CoverPath: outside},
		{ID: "escape", Cover: "/api/cover/escape", CoverPath: link},
		{ID: "external", Cover: "/api/cover/external", CoverPath: outside},
	}}
	token, err := pluginTouchTokens.new("community.tictactoe")
	if err != nil {
		t.Fatal(err)
	}
	call := func(addr, host, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/bridge", strings.NewReader(`{"method":"covers.sample","payload":{}}`))
		r.RemoteAddr = addr
		r.Header.Set("X-MuPiBox-Touch-Session", key)
		w := httptest.NewRecorder()
		api.handlePluginAppBridge(w, r, manager, "community.tictactoe")
		return w
	}
	for _, args := range [][3]string{{"192.168.249.1:123", "127.0.0.1:8090", token}, {"127.0.0.1:123", "example.com", token}, {"127.0.0.1:123", "127.0.0.1:8090", ""}} {
		if w := call(args[0], args[1], args[2]); w.Code != 403 {
			t.Fatalf("access not denied: %d", w.Code)
		}
	}
	w := call("127.0.0.1:123", "127.0.0.1:8090", token)
	if w.Code != 200 {
		t.Fatalf("sample failed: %d %s", w.Code, w.Body.String())
	}
	var result struct {
		Images []string `json:"images"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 1 {
		t.Fatalf("expected one unique local cover, got %d", len(result.Images))
	}
	if strings.Contains(w.Body.String(), "private-album") || strings.Contains(w.Body.String(), root) {
		t.Fatal("path leaked")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(result.Images[0], "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Dx() != 160 || img.Bounds().Dy() != 160 {
		t.Fatal("invalid thumbnail")
	}
	if _, err := manager.AppPermissionGrantsSet("community.tictactoe", "cover-art", false); err != nil {
		t.Fatal(err)
	}
	if w := call("127.0.0.1:123", "127.0.0.1:8090", token); w.Code != 403 {
		t.Fatalf("revocation not enforced: %d", w.Code)
	}
}

func TestPluginCoverArtRejectsInvalidAndLargeFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"invalid.jpg", "large.jpg"} {
		p := filepath.Join(root, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if name == "large.jpg" {
			if err := f.Truncate(5 << 20); err != nil {
				t.Fatal(err)
			}
		} else {
			_, _ = f.WriteString("not image")
		}
		_ = f.Close()
		if got := coverThumbnail(coverCandidate{root, name}); got != "" {
			t.Fatalf("accepted %s", name)
		}
	}
}
