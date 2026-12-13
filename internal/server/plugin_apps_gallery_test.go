package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestPluginGalleryImportPermissionAndOriginal(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	m := pluginAppManager()
	src := "community.sourcephoto"
	dst := "community.importphoto"
	srcApp, err := m.Install(photoFixturePackage(t, src, []string{"photo-save"}), []string{"photo-save"})
	if err != nil {
		t.Fatal(err)
	}
	perms := []string{"photo-save", "photo-import"}
	if _, err = m.Install(photoFixturePackage(t, dst, perms), perms); err != nil {
		t.Fatal(err)
	}
	api, db := enabledGalleryAPI(t)
	defer db.Close()
	api.GalleryDir = t.TempDir()
	raw := writeColoringTestPNG(t, filepath.Join(t.TempDir(), "source.png"))
	original, err := m.PhotosSave(src, raw, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	img := "/api/gallery/image/plugin-" + src + "/" + gallerySelectedKey("photos") + "/" + original.ID
	rpc := func(method, url, id string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"method": method, "payload": map[string]string{"url": url}})
		r := httptest.NewRequest("POST", "/gallery", bytes.NewReader(body))
		w := httptest.NewRecorder()
		api.handlePluginGallery(w, r, m, id)
		return w
	}
	if r := rpc("photos.album.import", img, src); r.Code != 403 {
		t.Fatalf("without import: %d", r.Code)
	}
	if r := rpc("photos.album.import", img, dst); r.Code != 404 {
		t.Fatalf("private source: %d %s", r.Code, r.Body.String())
	}
	settings := srcApp.Settings
	settings.GalleryPhotos = true
	if _, err = m.SetSettings(src, settings); err != nil {
		t.Fatal(err)
	}
	if r := rpc("photos.album.list", "", dst); r.Code != 200 {
		t.Fatalf("album list: %d %s", r.Code, r.Body.String())
	}
	if r := rpc("photos.album.get", img, dst); r.Code != 200 || !bytes.Equal(r.Body.Bytes(), raw) {
		t.Fatalf("album get: %d %s", r.Code, r.Body.String())
	}
	if r := rpc("photos.album.import", img, dst); r.Code != 201 {
		t.Fatalf("album import: %d %s", r.Code, r.Body.String())
	}
	list, err := m.PhotosList(dst, "originals")
	if err != nil || len(list) != 1 {
		t.Fatalf("originals: %v %v", list, err)
	}
	if _, got, err := m.PhotosGet(dst, list[0].ID, "originals"); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("copy changed", err)
	}
	if _, err = m.AppPermissionGrantsSet(src, "photo-save", false); err != nil {
		t.Fatal(err)
	}
	if r := rpc("photos.album.get", img, dst); r.Code != 404 {
		t.Fatalf("revoked source: %d", r.Code)
	}
	if _, err = m.AppPermissionGrantsSet(dst, "photo-import", false); err != nil {
		t.Fatal(err)
	}
	if r := rpc("photos.album.list", "", dst); r.Code != 403 {
		t.Fatalf("revoked import: %d", r.Code)
	}
}
func TestPluginGalleryRejectsProxyAndTraversal(t *testing.T) {
	for _, u := range []string{"https://example.com/api/gallery/image/a/b/c.png", "//example.com/api/gallery/image/a/b/c.png", "/api/admin/config", "/api/gallery/image/a/../c.png", "/api/gallery/image/a/b/c.png?url=https://example.com", "/api/gallery/image/a/b/c.svg", "/api/gallery/image/a/b/c.png?subdir=x&subdir=y"} {
		if _, err := pluginGalleryURL("photos.album.import", u); err == nil {
			t.Fatal("accepted", u)
		}
	}
}
