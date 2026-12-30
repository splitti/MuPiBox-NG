package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func uploadJPEG(t *testing.T, width, height int, shade uint8) string {
	t.Helper()
	picture := image.NewGray(image.Rect(0, 0, width, height))
	for i := range picture.Pix {
		picture.Pix[i] = color.Gray{Y: shade}.Y
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, picture, nil); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestGalleryUpload(t *testing.T) {
	a, db := externalMediaTestAPI(t)
	a.MusicDir = t.TempDir()
	photos := filepath.Join(a.MusicDir, "Fotos")
	mux := http.NewServeMux()
	a.registerGalleryUploadRoutes(mux)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/gallery/photos"+path, strings.NewReader(body)))
		var answer map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &answer)
		return w.Code, answer
	}
	first, second := uploadJPEG(t, 40, 30, 10), uploadJPEG(t, 40, 30, 200)
	if code, _ := call("PUT", "/Urlaub/a.jpg", first); code != http.StatusConflict {
		t.Fatalf("without an admin password: %d", code)
	}
	hash, err := hashAdminPassword("a-long-test-password-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}

	if code, answer := call("GET", "", ""); code != 200 || len(answer["albums"].([]any)) != 0 {
		t.Fatalf("empty box: %d %v", code, answer)
	}
	for _, step := range []struct {
		body, want string
		added      bool
	}{{first, "am Meer.jpg", true}, {first, "am Meer.jpg", false}, {second, "am Meer (2).jpg", true}} {
		if code, answer := call("PUT", "/Urlaub%202026/am%20Meer.jpg", step.body); code != 201 || answer["name"] != step.want || answer["added"] != step.added {
			t.Fatalf("upload: %d %v, want %s", code, answer, step.want)
		}
	}
	if code, answer := call("GET", "/Urlaub%202026", ""); code != 200 || len(answer["photos"].([]any)) != 2 {
		t.Fatalf("album: %d %v", code, answer)
	}
	if _, answer := call("GET", "", ""); answer["albums"].([]any)[0].(map[string]any)["name"] != "Urlaub 2026" {
		t.Fatalf("albums: %v", answer)
	}
	if entries, _ := os.ReadDir(filepath.Join(photos, "Urlaub 2026")); len(entries) != 2 {
		t.Fatalf("left over files: %v", entries)
	}

	// Nothing but a usable JPEG, and nothing outside the photo folder.
	for body, want := range map[string]int{"": 415, "<svg>": 415, "GIF89a": 415,
		uploadJPEG(t, galleryUploadPixel+1, 1, 0): 415, first + strings.Repeat("x", galleryUploadLimit): 413} {
		if code, _ := call("PUT", "/Urlaub%202026/x.jpg", body); code != want {
			t.Errorf("%.10q: %d, want %d", body, code, want)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "geheim.jpg"), []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(photos, "Link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "geheim.jpg"), filepath.Join(photos, "Urlaub 2026", "link.jpg")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/..%2F..%2Fetc/x.jpg", "/%2Eversteckt/x.jpg", "/Link/x.jpg", "/Urlaub%202026/..%2Fx.jpg", "/Urlaub%202026/%2Ex.jpg", "/a%5Cb/x.jpg"} {
		if code, _ := call("PUT", path, first); code < 400 || code >= 500 {
			t.Errorf("PUT %s: %d", path, code)
		}
	}
	for _, path := range []string{"/Link/geheim.jpg", "/Urlaub%202026/link.jpg", "/Urlaub%202026/fehlt.jpg"} {
		if code, _ := call("GET", path, ""); code < 400 || code >= 500 {
			t.Errorf("GET %s: %d", path, code)
		}
		if code, _ := call("DELETE", path, ""); code < 400 || code >= 500 {
			t.Errorf("DELETE %s: %d", path, code)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "geheim.jpg")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Fatalf("written outside: %v", entries)
	}
}

// An own choice of photo folders follows new and removed albums.
func TestGalleryUploadKeepsTheChosenFolders(t *testing.T) {
	a, db := externalMediaTestAPI(t)
	a.MusicDir = t.TempDir()
	hash, err := hashAdminPassword("a-long-test-password-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.MusicDir, "Bilder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveGalleryLocalFolders([]string{"Bilder"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerGalleryUploadRoutes(mux)
	call := func(method, path, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/gallery/photos"+path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
	}
	chosen := func(want ...string) {
		t.Helper()
		selection, err := db.LoadGalleryLocalFolders()
		if err != nil || !selection.Configured || !slices.Equal(selection.Paths, want) {
			t.Fatalf("chosen %v (%v), want %v", selection.Paths, err, want)
		}
	}
	call("PUT", "/Oma/a.jpg", uploadJPEG(t, 8, 8, 1), 201)
	chosen("Bilder", "Fotos/Oma")
	call("PUT", "/Oma/b.jpg", uploadJPEG(t, 8, 8, 2), 201)
	chosen("Bilder", "Fotos/Oma")
	call("DELETE", "/Oma/a.jpg", "", 204)
	chosen("Bilder", "Fotos/Oma")
	call("DELETE", "/Oma/b.jpg", "", 204)
	chosen("Bilder")
	if _, err := os.Stat(filepath.Join(a.MusicDir, "Fotos", "Oma")); !os.IsNotExist(err) {
		t.Fatalf("the empty album stays: %v", err)
	}
}
