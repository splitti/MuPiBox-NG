package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mupibox/internal/store"
	"mupibox/internal/themepacks"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCommunityThemeCatalogDigestAndManifest(t *testing.T) {
	t.Setenv("MUPIBOX_THEMES_DIR", t.TempDir())
	pkg := exampleThemePack(t)
	hash := sha256.Sum256(pkg)
	e := themepacks.CatalogEntry{ID: "community.test-theme", Name: "Sample Theme", Version: "1.0.0", ReleaseTag: "v1.0.0-preview.1", Asset: "test-theme.mupitheme", SHA256: hex.EncodeToString(hash[:])}
	catalog := themepacks.Catalog{Schema: 1, Themes: []themepacks.CatalogEntry{e}}
	old := newCommunityThemeCatalogService
	var tampered bool
	newCommunityThemeCatalogService = func() *themepacks.CatalogService {
		result := themepacks.NewCatalogService()
		result.Client.Transport = catalogTestTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Hostname() {
			case "raw.githubusercontent.com":
				data, _ := json.Marshal(catalog)
				return pluginCatalogResponse(200, data), nil
			case "github.com":
				b := pkg
				if tampered {
					b = append([]byte(nil), pkg...)
					b[len(b)-1] ^= 1
				}
				return pluginCatalogResponse(200, b), nil
			}
			return pluginCatalogResponse(404, []byte("unknown")), nil
		})
		return result
	}
	t.Cleanup(func() { newCommunityThemeCatalogService = old })
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark"})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, url string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if body != nil && body[0] == '{' {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if r := call("GET", "/api/admin/themes/catalog", nil, nil); r.Code == 200 {
		t.Fatal("catalog access without Admin password allowed")
	}
	if r := call("PUT", "/api/admin/password", []byte(`{"current_password":"","new_password":"secure-admin-pass1"}`), nil); r.Code != 200 {
		t.Fatalf("password %d %s", r.Code, r.Body)
	}
	r := call("POST", "/api/admin/login", []byte(`{"password":"secure-admin-pass1"}`), nil)
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("login failed")
	}
	r = call("GET", "/api/admin/themes/catalog", nil, cookie)
	if r.Code != 200 || !strings.Contains(r.Body.String(), e.ID) {
		t.Fatalf("catalog %d %s", r.Code, r.Body)
	}
	path := "/api/admin/themes/catalog/" + e.ID + "/install"
	wrong := []byte(`{"version":"1.0.0","sha256":"bad"}`)
	if r = call("POST", path, wrong, cookie); r.Code != 409 {
		t.Fatalf("stale digest accepted: %d %s", r.Code, r.Body)
	}
	payload, _ := json.Marshal(map[string]string{"version": e.Version, "sha256": e.SHA256})
	tampered = true
	if r = call("POST", path, payload, cookie); r.Code != 502 {
		t.Fatalf("modified package accepted: %d %s", r.Code, r.Body)
	}
	tampered = false
	if r = call("POST", path, payload, cookie); r.Code != 201 {
		t.Fatalf("verified package not installed: %d %s", r.Code, r.Body)
	}
}
