package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

// The new catalog through the real routes: what the box release means for an
// app is decided here, not in the browser.
func TestStoreFeedRoutesRespectTheBoxRelease(t *testing.T) {
	pkg := examplePluginPayload(t)
	digest := sha256.Sum256(pkg)
	entry := pluginapps.CatalogEntry{ID: "community.tictactoe", Name: "Tic Tac Toe", Category: "games", Author: "A", Version: "0.1.0",
		ReleaseTag: "v0.1.0-preview.3", Asset: "tic-tac-toe.mupiapp", SHA256: hex.EncodeToString(digest[:]), Permissions: []string{"storage", "controller"}, MinNG: "1.2.0"}
	feed, err := json.Marshal(map[string]any{"schema": 2, "apps": []any{entry, "broken"}})
	if err != nil {
		t.Fatal(err)
	}
	old := newPluginAppCatalogService
	t.Cleanup(func() { newPluginAppCatalogService = old })
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		service := pluginapps.NewCatalogService()
		service.Client.Transport = catalogTestTransport(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.String() == pluginapps.StoreFeedURL:
				return pluginCatalogResponse(200, feed), nil
			case r.URL.Hostname() == "github.com":
				return pluginCatalogResponse(200, pkg), nil
			}
			return nil, errors.New("unexpected request")
		})
		return service
	}
	install, err := json.Marshal(map[string]any{"version": entry.Version, "sha256": entry.SHA256, "approved_permissions": entry.Permissions})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		release          string
		details, install int
	}{{"1.1.9", 409, 409}, {"1.2.0-test.8", 200, 201}} {
		t.Run(c.release, func(t *testing.T) {
			t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
			db, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}})
			if _, err := db.EnsureBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			handler := (&API{Store: db, Version: c.release}).Handler()
			var cookie *http.Cookie
			call := func(method, uri, body string, want int) string {
				t.Helper()
				req := httptest.NewRequest(method, uri, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				if cookie != nil {
					req.AddCookie(cookie)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("%s %s: %d, want %d: %s", method, uri, rec.Code, want, rec.Body)
				}
				for _, got := range rec.Result().Cookies() {
					if got.Name == adminSessionCookie && got.MaxAge > 0 {
						cookie = got
					}
				}
				return rec.Body.String()
			}
			call("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin-pass1"}`, 200)
			call("POST", "/api/admin/login", `{"password":"secure-admin-pass1"}`, 200)
			list := call("GET", "/api/admin/plugin-apps/catalog", "", 200)
			if strings.Contains(list, `"incompatible":true`) != (c.install == 409) || !strings.Contains(list, entry.ID) {
				t.Fatal(list)
			}
			call("GET", "/api/admin/community-plugin-catalog/"+entry.ID+"/details", "", c.details)
			call("POST", "/api/admin/plugin-apps/catalog/"+entry.ID+"/install", string(install), c.install)
		})
	}
}
