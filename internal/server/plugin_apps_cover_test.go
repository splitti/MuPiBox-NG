package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"mupibox/internal/store"
)

func TestPluginAppCoverForAdmin(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	for name, body := range map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.cover-probe","name":"Probe","version":"1.0.0","runtime":"web","entry":"index.html","icon":"icon.svg","cover":"assets/cover.png"}`,
		"index.html":    "<!doctype html><html><head></head></html>", "icon.svg": "<svg xmlns=\"http://www.w3.org/2000/svg\"/>",
		"assets/cover.png": "\x89PNG\r\n\x1a\nprobe", "secret.txt": "x",
	} {
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	m := pluginAppManager()
	app, err := m.Install(payload.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := (&API{Store: db}).Handler()
	cookie := adminSessionForTest(t, h)
	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr, r.Host = "192.168.1.20:1234", "box.local"
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const cover = "/api/admin/plugin-apps/community.cover-probe/cover"
	if w := get(cover, cookie); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(w.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatalf("cover of a disabled app: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := get(cover, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("without login: %d", w.Code)
	}
	if w := get("/api/admin/plugin-apps/community.missing/cover", cookie); w.Code != 404 {
		t.Fatalf("unknown app: %d", w.Code)
	}
	if w := get("/api/plugin-apps/assets/community.cover-probe/assets/cover.png", cookie); w.Code == 200 {
		t.Fatal("the children's route must stay closed for a disabled app")
	}
}
