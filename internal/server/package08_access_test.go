package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestPackage08RoutesNeedAdminLogin(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db, Library: scannedLibrary(t, "Alpha/1.mp3")}).Handler()
	for _, route := range []string{
		"GET /api/admin/library/download?path=Alpha",
		"GET /api/admin/listening/albums",
		"PUT /api/admin/listening/albums",
		"GET /api/admin/cover-search",
		"PUT /api/admin/cover-search",
		"POST /api/admin/cover-search",
		"DELETE /api/admin/cover-search/x",
		"GET /api/admin/cover-search/offers?q=ab",
		"PUT /api/admin/cover-search/x",
		"GET /api/admin/podcast/selection?url=https://pod.example/f",
		"PUT /api/admin/podcast/selection",
		"GET /api/admin/podcast/marks",
		"PUT /api/admin/podcast/marks",
	} {
		method, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", route, w.Code)
		}
	}
}

// The mark the admin sets must be found under the very items the display shows.
func TestAdminMarkReachesDisplayItems(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db, Library: scannedLibrary(t, "Band/Alpha/1.mp3", "Gamma/1.mp3")}
	admin := http.NewServeMux()
	a.registerListeningAdminRoutes(admin)
	a.registerListeningStatusRoutes(admin)
	call := func(method, url string, body any) []byte {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, url, strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	items := append(a.localBrowseHomeItems(""), a.localBrowseHomeItems("Band")...)
	for _, found := range localLibrarySearch(a.Library, "gamma", 10, "de") {
		items = append(items, HomeItem{ID: found.ProviderID, Kind: found.ProviderType, Title: found.Name, Provider: found.Provider, PlaybackTarget: found.PlaybackTarget})
	}
	var listed struct{ Albums []listeningAlbum }
	if err := json.Unmarshal(call("GET", "/api/admin/listening/albums", nil), &listed); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, album := range listed.Albums {
		ids = append(ids, album.ID)
	}
	call("PUT", "/api/admin/listening/albums", map[string]any{"ids": ids, "status": "completed"})
	var resolved struct{ Statuses map[string]ListeningStatus }
	if err := json.Unmarshal(call("POST", "/api/listening-status/resolve", map[string]any{"items": items}), &resolved); err != nil {
		t.Fatal(err)
	}
	albums := 0
	for _, item := range items {
		normalizeHomeItemTargets(&item)
		if item.PlaybackTarget == nil || item.PlaybackTarget.Type != "local-folder" {
			continue
		}
		albums++
		if got := resolved.Statuses[favoriteKey(item)].ManualStatus; got != "completed" {
			t.Errorf("%s (%+v): %q", item.Title, *item.PlaybackTarget, got)
		}
	}
	if albums < 3 {
		t.Fatalf("only %d albums in %+v", albums, items)
	}
}

func TestAdminMarksSpotifyAlbums(t *testing.T) {
	r := newChildRig(t)
	albums := r.a.providerAlbums()
	if len(albums) == 0 {
		t.Fatal("no Spotify albums listed")
	}
	row := HomeRowConfig{ID: "spotify", Provider: "spotify"}
	var item HomeItem
	for _, it := range r.a.homeItemsForRow(row) {
		if favoriteKey(it) == albums[0].ID {
			item = it
		}
	}
	mux := http.NewServeMux()
	r.a.registerListeningAdminRoutes(mux)
	raw, err := json.Marshal(map[string]any{"ids": []string{albums[0].ID}, "status": "completed"})
	r.must(err)
	req := httptest.NewRequest("PUT", "/api/admin/listening/albums", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	overrides, err := r.db.ListeningOverridesForProfile("")
	r.must(err)
	if w.Code != http.StatusOK || item.PlaybackTarget == nil || overrides[favoriteKey(item)] != "completed" {
		t.Fatal(w.Code, w.Body.String(), overrides)
	}
}

// For a child, with a NAS album beside the own music.
func TestAdminMarksForAChildAndNAS(t *testing.T) {
	r := newChildRig(t)
	lib := scannedLibrary(t, "Alpha/1.mp3")
	nas := library.Folder{ID: "nas-album", Name: "NAS Album", Relative: "NAS Album", Source: "nas1", Tracks: lib.Folders[0].Tracks}
	lib.Folders = append(lib.Folders, nas)
	r.a.Library = lib
	r.a.mutateParentalRuntime(true, func(s *store.ParentalRuntimeState) {
		s.Profiles = map[string]store.ParentalProfile{"mia": {Name: "Mia"}}
		s.ActiveProfile = "mia"
	})
	mux := http.NewServeMux()
	r.a.registerListeningAdminRoutes(mux)
	r.a.registerListeningStatusRoutes(mux)
	call := func(method, url string, body, out any) {
		raw, err := json.Marshal(body)
		r.must(err)
		req := httptest.NewRequest(method, url, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body)
		}
		r.must(json.Unmarshal(w.Body.Bytes(), out))
	}
	var listed struct{ Albums []listeningAlbum }
	call("GET", "/api/admin/listening/albums?profile=mia", nil, &listed)
	ids, sources := []string{}, map[string]bool{}
	for _, album := range listed.Albums {
		ids, sources[album.Source] = append(ids, album.ID), true
	}
	if !sources["nas-library"] || !sources["local-library"] {
		t.Fatalf("%+v", listed.Albums)
	}
	var changed struct{ Albums []listeningAlbum }
	call("PUT", "/api/admin/listening/albums", map[string]any{"profile": "mia", "ids": ids, "status": "completed"}, &changed)
	items := r.a.localBrowseHomeItems("")
	for _, it := range r.a.homeItemsForRow(HomeRowConfig{ID: "spotify", Provider: "spotify"}) {
		if it.PlaybackTarget != nil && sources["spotify"] && strings.Contains(it.PlaybackTarget.Type, "album") {
			items = append(items, it)
		}
	}
	items = append(items, HomeItem{ID: nas.ID, Kind: "local-folder", Title: nas.Name, Provider: "nas-library", Command: coreFolderCommand(nas.ID)})
	var resolved struct{ Statuses map[string]ListeningStatus }
	call("POST", "/api/listening-status/resolve", map[string]any{"items": items}, &resolved)
	for _, item := range items {
		normalizeHomeItemTargets(&item)
		if got := resolved.Statuses[favoriteKey(item)].ManualStatus; got != "completed" {
			t.Errorf("%s (%s): %q", item.Title, favoriteKey(item), got)
		}
	}
}
