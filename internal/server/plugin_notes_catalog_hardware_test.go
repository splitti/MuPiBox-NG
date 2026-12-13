//go:build qtguest_hardware

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
	"mupibox/internal/store"
)

func TestNotesCatalogOnHardware(t *testing.T) {
	fixture := os.Getenv("MUPIBOX_NOTES_CATALOG_FIXTURE")
	if fixture == "" {
		t.Skip("requires a signed Lost Notes archive and a separate hardware QA session")
	}
	if !qtguest.Available() {
		t.Fatal("Qt compositor, runner or system agent unavailable")
	}
	var reply struct {
		App pluginapps.CatalogEntry
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	feed, payload := read("lost-notes.json"), read("lost-notes.mupiapp")
	if err := json.Unmarshal(feed, &reply); err != nil {
		t.Fatal(err)
	}
	entry := reply.App
	root := pluginapps.NotesAppsDir
	appPath := filepath.Join(root, "installed", pluginapps.NotesID)
	if _, err := os.Lstat(appPath); !os.IsNotExist(err) {
		t.Fatal("refusing to alter an existing Lost Notes installation")
	}
	t.Cleanup(func() { _ = os.RemoveAll(appPath) })
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", root)
	old := newPluginAppCatalogService
	t.Cleanup(func() { newPluginAppCatalogService = old })
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		service := pluginapps.NewCatalogService()
		service.Client.Transport = catalogTestTransport(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.URL.String() == pluginapps.CatalogURL:
				metadata, _ := json.Marshal(pluginapps.Catalog{Schema: 1, Apps: []pluginapps.CatalogEntry{{
					ID: "community.demo", Name: "Demo", Category: "games", Version: "0.1.0",
					ReleaseTag: "v0.1.0", Asset: "demo.mupiapp", SHA256: strings.Repeat("0", 64),
				}}})
				return pluginCatalogResponse(200, metadata), nil
			case strings.HasSuffix(req.URL.Path, "/catalog/lost-notes.json"):
				return pluginCatalogResponse(200, feed), nil
			case strings.HasSuffix(req.URL.Path, "/"+entry.Asset):
				return pluginCatalogResponse(200, payload), nil
			case req.URL.String() == pluginapps.CatalogDatesURL:
				return pluginCatalogResponse(404, nil), nil
			default:
				return nil, errors.New("unexpected hardware-test catalog request")
			}
		})
		return service
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", Theme: "modern-dark", Display: store.DisplaySettings{Brightness: 80}, Audio: store.AudioSettings{StartupVolume: 0, MaxVolume: 5},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true},
			CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true}},
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, path string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	password := `{"password":"notes-hardware-fixture1"}`
	if rec := call("PUT", "/api/admin/password", []byte(`{"current_password":"","new_password":"notes-hardware-fixture1"}`), nil); rec.Code != 200 {
		t.Fatalf("fixture admin setup: %d %s", rec.Code, rec.Body)
	}
	rec := call("POST", "/api/admin/login", []byte(password), nil)
	if rec.Code != 200 {
		t.Fatalf("fixture login: %d %s", rec.Code, rec.Body)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no fixture admin cookie")
	}
	rec = call("GET", "/api/admin/plugin-apps/catalog", nil, cookie)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), pluginapps.NotesID) {
		t.Fatalf("catalog feed: %d %s", rec.Code, rec.Body)
	}
	details := call("GET", "/api/admin/community-plugin-catalog/"+entry.ID+"/details", nil, cookie)
	if details.Code != 200 {
		t.Fatalf("catalog package details: %d %s", details.Code, details.Body)
	}
	intent, _ := json.Marshal(map[string]any{"version": entry.Version, "sha256": entry.SHA256, "approved_permissions": entry.Permissions})
	rec = call("POST", "/api/admin/plugin-apps/catalog/"+entry.ID+"/install", intent, cookie)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"runtime":"qtquick"`) {
		t.Fatalf("catalog install: %d %s", rec.Code, rec.Body)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{}, 1)
	var guestRuns atomic.Int32
	httpQA := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/notes-qa-complete" {
			w.WriteHeader(204)
			w.(http.Flusher).Flush()
			select {
			case done <- struct{}{}:
			default:
			}
			return
		}
		if r.URL.Path == "/api/plugin-apps/touch/official.mupi-lost-notes/qt-guest" {
			guestRuns.Add(1)
		}
		handler.ServeHTTP(w, r)
	})}
	defer httpQA.Close()
	go httpQA.Serve(listener)
	t.Log("LOST_NOTES_CATALOG_QA_READY")
	select {
	case <-done:
		if count := guestRuns.Load(); count != 2 {
			t.Fatalf("expected two real menu-selected guest sessions, got %d", count)
		}
		t.Log("LOST_NOTES_SIGNED_CATALOG_AND_MENU_OK")
	case <-time.After(100 * time.Second):
		t.Fatal("hardware QA did not return from both guest sessions")
	}
}
