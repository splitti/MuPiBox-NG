package server

import (
	"crypto/tls"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHAFavoritesOpaqueAndFiltered(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59", BlockedProviders: []string{"spotify"}})
	api := &API{Store: db}
	for _, item := range []HomeItem{
		{Title: "Radio", Provider: "radio", PlaybackTarget: &PlaybackTarget{Provider: "radio", Type: "radio-station", ID: "private-station"}},
		{Title: "Blocked", Provider: "spotify", PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: "spotify:album:a"}},
		{Title: "Browse", Provider: "spotify", BrowseTarget: &ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "a"}},
	} {
		body, _ := json.Marshal(item)
		if _, err := db.ToggleMediaFavorite(favoriteKey(item), string(body)); err != nil {
			t.Fatal(err)
		}
	}
	items, err := api.haFavorites()
	if err != nil || len(items) != 1 || items[0].Title != "Radio" || len(items[0].ID) != 64 {
		t.Fatalf("favorites: %+v %v", items, err)
	}
	raw, _ := json.Marshal(items[0])
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || len(decoded) != 3 {
		t.Fatalf("unexpected public fields: %s", raw)
	}
	mux := http.NewServeMux()
	api.registerHAFavoritesRoutes(mux)
	for _, route := range []struct{ method, path string }{{"GET", "/api/ha/v1/favorites"}, {"POST", "/api/ha/v1/favorites/play"}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(route.method, route.path, nil))
		if w.Code != 426 {
			t.Fatalf("TLS required: %d", w.Code)
		}
	}
}

func TestHAFavoritesReadControlScopesAndDeletion(t *testing.T) {
	a, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.Store = db
	a.HAV1, err = NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := HomeItem{Title: "Local", Provider: "local-library", PlaybackTarget: &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: folderID}}
	raw, _ := json.Marshal(item)
	if _, err := db.ToggleMediaFavorite(favoriteKey(item), string(raw)); err != nil {
		t.Fatal(err)
	}
	token := func(id string, scopes []string) string {
		a.HAV1.lastStart = time.Time{} // allow the second independent test pairing without waiting
		a.HAV1.arm()
		pairing, code, err := a.HAV1.start(id, "Test", scopes)
		if err != nil {
			t.Fatal(err)
		}
		tok, _, err := a.HAV1.confirm(pairing, id, code)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	reader := token("read-client-1", []string{"read"})
	controller := token("control-client-2", []string{"read", "control"})
	mux := http.NewServeMux()
	a.registerHAFavoritesRoutes(mux)
	call := func(method, path, body, tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.TLS = &tls.ConnectionState{}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	const list = "/api/ha/v1/favorites"
	const play = "/api/ha/v1/favorites/play"
	if got := call("GET", list, "", ""); got.Code != 401 {
		t.Fatalf("unauthorized: %d", got.Code)
	}
	rec := call("GET", list, "", reader)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var result struct{ Favorites []haFavorite }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || len(result.Favorites) != 1 {
		t.Fatal(rec.Body.String())
	}
	body, _ := json.Marshal(map[string]string{"id": result.Favorites[0].ID})
	if got := call("POST", play, string(body), reader); got.Code != 403 {
		t.Fatalf("read-only control: %d", got.Code)
	}
	if got := call("POST", play, string(body), controller); got.Code != 200 || a.Player.Status().State != "playing" {
		t.Fatalf("play: %d %s", got.Code, got.Body.String())
	}
	if _, err := db.ToggleMediaFavorite(favoriteKey(item), string(raw)); err != nil {
		t.Fatal(err)
	}
	if got := call("POST", play, string(body), controller); got.Code != 404 {
		t.Fatalf("deleted favorite: %d", got.Code)
	}
}
