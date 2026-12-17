package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

type catalogTestTransport func(*http.Request) (*http.Response, error)

func (f catalogTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func pluginCatalogResponse(status int, bytes []byte) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytesNewReader(bytes)), Header: make(http.Header), ContentLength: int64(len(bytes))}
}
func bytesNewReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

func TestPluginCatalogAdminOnlyAndVerifiedInstall(t *testing.T) {
	pluginRoot := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", pluginRoot)
	pkg := examplePluginPayload(t)
	digest := sha256.Sum256(pkg)
	entry := pluginapps.CatalogEntry{ID: "community.tictactoe", Name: "Tic Tac Toe", Description: "Demo", Category: "games", Author: "MuPiBox Community", Version: "0.1.0", ReleaseTag: "v0.1.0-preview.3", Asset: "tic-tac-toe.mupiapp", SHA256: hex.EncodeToString(digest[:]), Permissions: []string{"storage", "controller"}}
	catalog := pluginapps.Catalog{Schema: 1, Apps: []pluginapps.CatalogEntry{entry}}
	var downloadTampered bool
	old := newPluginAppCatalogService
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		client := pluginapps.NewCatalogService()
		client.Client.Transport = catalogTestTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Hostname() {
			case "raw.githubusercontent.com":
				data, _ := json.Marshal(catalog)
				return pluginCatalogResponse(200, data), nil
			case "github.com":
				b := pkg
				if downloadTampered {
					b = append([]byte(nil), pkg...)
					b[len(b)-1] ^= 1
				}
				return pluginCatalogResponse(200, b), nil
			}
			return nil, errors.New("unexpected network origin")
		})
		return client
	}
	t.Cleanup(func() { newPluginAppCatalogService = old })
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, uri string, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, uri, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if strings.HasPrefix(body, "{") {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog", "", nil); r.Code == 200 {
		t.Fatal("anonymous catalog request allowed")
	}
	if r := call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", "{}", nil); r.Code == 201 {
		t.Fatal("anonymous install allowed")
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog/likes", "", nil); r.Code == 200 {
		t.Fatal("anonymous likes read allowed")
	}
	if r := call("PUT", "/api/admin/plugin-apps/catalog/community.tictactoe/like", `{"liked":true}`, nil); r.Code == 200 {
		t.Fatal("anonymous likes write allowed")
	}

	r := call("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin-pass1"}`, nil)
	if r.Code != 200 {
		t.Fatalf("setup password: %d %s", r.Code, r.Body)
	}
	r = call("POST", "/api/admin/login", `{"password":"secure-admin-pass1"}`, nil)
	if r.Code != 200 {
		t.Fatalf("login: %d %s", r.Code, r.Body)
	}
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no valid admin session")
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog/likes", "", cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"likes":{}`) {
		t.Fatalf("initial likes: %d %s", r.Code, r.Body)
	}
	if r := call("PUT", "/api/admin/plugin-apps/catalog/community.tictactoe/like", `{"liked":"yes"}`, cookie); r.Code != 400 {
		t.Fatalf("invalid vote accepted %d", r.Code)
	}
	if r := call("PUT", "/api/admin/plugin-apps/catalog/community.tictactoe/like", `{"liked":true}`, cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"community.tictactoe":true`) {
		t.Fatalf("like failed %d %s", r.Code, r.Body)
	}
	// An update or a directory cleanup must not erase the votes now in SQLite.
	if err := os.Remove(filepath.Join(pluginRoot, ".catalog-likes.json")); err != nil {
		t.Fatal(err)
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog/likes", "", cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"community.tictactoe":true`) {
		t.Fatalf("like lost after deleting legacy file %d %s", r.Code, r.Body)
	}
	if r := call("PUT", "/api/admin/plugin-apps/catalog/community.tictactoe/like", `{"liked":false}`, cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"likes":{}`) {
		t.Fatalf("unlike failed %d %s", r.Code, r.Body)
	}
	// Old rollback builds still use the JSON file, but SQLite must never
	// import an outdated like after the first migration.
	if _, err := pluginapps.SetCatalogLike(pluginRoot, "community.tictactoe", true); err != nil {
		t.Fatal(err)
	}
	if r := call("GET", "/api/admin/plugin-apps/catalog/likes", "", cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"likes":{}`) {
		t.Fatalf("stale legacy file resurrected an unlike: %d %s", r.Code, r.Body)
	}
	r = call("GET", "/api/admin/plugin-apps/catalog", "", cookie)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "community.tictactoe") {
		t.Fatalf("catalog status %d: %s", r.Code, r.Body)
	}
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", `{"version":"0.1.0","sha256":"bad","approved_permissions":["storage","controller"]}`, cookie); r.Code != 409 {
		t.Fatalf("stale catalog install: %d %s", r.Code, r.Body)
	}
	approved, _ := json.Marshal(map[string]any{"version": entry.Version, "sha256": entry.SHA256, "approved_permissions": []string{"storage", "controller"}})
	missing, _ := json.Marshal(map[string]any{"version": entry.Version, "sha256": entry.SHA256, "approved_permissions": []string{"storage"}})
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(missing), cookie); r.Code != 403 {
		t.Fatalf("missing permission approved: %d %s", r.Code, r.Body)
	}
	updateOnly, _ := json.Marshal(map[string]any{"version": entry.Version, "sha256": entry.SHA256, "approved_permissions": entry.Permissions, "update_only": true})
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(updateOnly), cookie); r.Code != 409 {
		t.Fatalf("bulk update allowed new app: %d %s", r.Code, r.Body)
	}
	downloadTampered = true
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(approved), cookie); r.Code != 502 {
		t.Fatalf("tampered zip accepted: %d %s", r.Code, r.Body)
	}
	downloadTampered = false
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(approved), cookie); r.Code != 201 {
		t.Fatalf("official catalog install failed: %d %s", r.Code, r.Body)
	}
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(updateOnly), cookie); r.Code != 409 {
		t.Fatalf("bulk update allowed same version: %d %s", r.Code, r.Body)
	}
	if r = call("GET", "/api/admin/plugin-apps", "", cookie); r.Code != 200 || !strings.Contains(r.Body.String(), entry.ID) {
		t.Fatalf("installed app missing: %d %s", r.Code, r.Body)
	}
	if r = call("PUT", "/api/admin/plugin-apps/community.tictactoe/enabled", `{"enabled":false}`, cookie); r.Code != 200 {
		t.Fatalf("disable app: %d", r.Code)
	}
	if r = call("POST", "/api/admin/plugin-apps/catalog/community.tictactoe/install", string(approved), cookie); r.Code != 201 || !strings.Contains(r.Body.String(), `"enabled":false`) {
		t.Fatalf("update re-enabled blocked app: %d %s", r.Code, r.Body)
	}
}

func TestCommunityCatalogLikesMigratesLegacyFileToDatabase(t *testing.T) {
	pluginRoot := filepath.Join(t.TempDir(), "plugin-apps")
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", pluginRoot)
	if _, err := pluginapps.SetCatalogLike(pluginRoot, "community.mupi-chess", true); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	likes, err := api.communityCatalogLikes(pluginAppManager())
	if err != nil || !likes["community.mupi-chess"] {
		t.Fatalf("legacy vote not migrated: %v %v", likes, err)
	}
	if err := os.Remove(filepath.Join(pluginRoot, ".catalog-likes.json")); err != nil {
		t.Fatal(err)
	}
	likes, err = api.communityCatalogLikes(pluginAppManager())
	if err != nil || !likes["community.mupi-chess"] {
		t.Fatalf("SQLite vote lost after deleting legacy data: %v %v", likes, err)
	}
}
