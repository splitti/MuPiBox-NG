package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
)

func TestCommunityAppGalleryOptInAndRevocation(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	id := "community.fotos"
	app, err := manager.Install(photoFixturePackage(t, id, []string{"photo-save"}), []string{"photo-save"})
	if err != nil {
		t.Fatal(err)
	}
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	api.GalleryDir = t.TempDir()
	handler := api.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	photoPath := filepath.Join(t.TempDir(), "one.png")
	photoData := writeColoringTestPNG(t, photoPath)
	saved, err := manager.PhotosSave(id, photoData, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	albumKey := gallerySelectedKey("photos")
	galleryID := "plugin-" + id
	imagePath := "/api/gallery/image/" + galleryID + "/" + albumKey + "/" + saved.ID
	// Existing photo-save data remains private until a separate host opt-in.
	if r := get(imagePath); r.Code != http.StatusNotFound {
		t.Fatalf("private image exposed: %d", r.Code)
	}
	initial := get("/api/gallery/albums")
	if strings.Contains(initial.Body.String(), galleryID) {
		t.Fatal("private album appeared in gallery list")
	}
	presentation := app.Settings
	presentation.GalleryPhotos = true
	presentation.Category = "creative"
	if _, err := manager.SetSettings(id, presentation); err != nil {
		t.Fatal(err)
	}
	api.galleryForgetSources()
	response := get("/api/gallery/albums")
	if response.Code != 200 {
		t.Fatalf("albums %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Albums []galleryAlbum `json:"albums"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	var chosen *galleryAlbum
	for i := range result.Albums {
		if result.Albums[i].Source == galleryID {
			chosen = &result.Albums[i]
			break
		}
	}
	if chosen == nil || chosen.Count != 1 {
		t.Fatalf("photo gallery not registered: %+v", result.Albums)
	}
	photos := galleryFirstPage(t, get, *chosen)
	if len(photos) != 1 {
		t.Fatalf("incorrect photo listing %+v", photos)
	}
	shown := get(photos[0].URL)
	if shown.Code != 200 || !bytes.Equal(shown.Body.Bytes(), photoData) {
		t.Fatalf("photo content %d", shown.Code)
	}
	// Even the already cached album must become inaccessible immediately.
	presentation.GalleryPhotos = false
	if _, err := manager.SetSettings(id, presentation); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{imagePath, chosen.PhotosURL} {
		if r := get(uri); r.Code == http.StatusOK {
			t.Fatalf("cached gallery was not revoked: %s", uri)
		}
	}
	presentation.GalleryPhotos = true
	if _, err := manager.SetSettings(id, presentation); err != nil {
		t.Fatal(err)
	}
	// Symlink substitution after caching must not allow access outside the app.
	originalDir := filepath.Join(manager.Root, "data", id, "photos")
	other := t.TempDir()
	if err := os.Rename(originalDir, originalDir+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, originalDir); err != nil {
		t.Fatal(err)
	}
	if r := get(imagePath); r.Code == 200 {
		t.Fatal("symlinked plugin data leaked via stale gallery source")
	}
	if err := manager.SetEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	if r := get(imagePath); r.Code == 200 {
		t.Fatal("disabled plugin photo still accessible")
	}
}

func TestPluginPresentationEndpointRequiresAdmin(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	handler := api.Handler()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/plugin-apps/community.any/presentation",
		strings.NewReader(`{"category":"games","background":"system","showBackButton":true,"showSystemInfo":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("unauthenticated host UI mutation allowed")
	}
	if err := pluginapps.ValidatePermissions([]string{"photo-save"}); err != nil {
		t.Fatal(err)
	}
}
