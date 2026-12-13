package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFavoritesTogglePersistAndHomeCategory(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	h := api.Handler()
	item := HomeItem{ID: "spotify-album-1", Kind: "spotify-album", Provider: "spotify", Title: "Album",
		PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", ID: "album1", URI: "spotify:album:album1"}}
	toggle := func() (bool, string) {
		body, _ := json.Marshal(map[string]any{"item": item})
		req := httptest.NewRequest(http.MethodPost, "/api/favorites/toggle", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("toggle %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out["saved"].(bool), out["key"].(string)
	}
	saved, key := toggle()
	if !saved || key != "spotify|spotify-album|spotify:album:album1" {
		t.Fatalf("save=%v key=%q", saved, key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/favorites", nil))
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	var got struct{ Items []HomeItem }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].PlaybackTarget == nil || got.Items[0].PlaybackTarget.URI != item.PlaybackTarget.URI {
		t.Fatalf("favorites payload: %+v", got)
	}
	if h := api.Home(); len(h.Categories) == 0 || h.Categories[0].ID != "__favorites" || len(h.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("favorites Home category: %+v", h)
	}
	if save, _ := toggle(); save {
		t.Fatal("second tap must remove favorite")
	}
	if favs, _, err := api.favoriteItems(); err != nil || len(favs) != 0 {
		t.Fatalf("toggle deletion: %v %v", favs, err)
	}
}

func TestFavoriteProviderNeutralIdentityAndValidation(t *testing.T) {
	for _, item := range []HomeItem{
		{Title: "Local", Provider: "local-library", PlaybackTarget: &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: "f1"}},
		{Title: "Podcast", Provider: "podcast", PlaybackTarget: &PlaybackTarget{Provider: "podcast", Type: "podcast-episode", ID: "ep", URI: "https://example.com/ep.mp3"}},
		{Title: "Audible", Provider: "audible", PlaybackTarget: &PlaybackTarget{Provider: "audible", Type: "audible-book", ID: "ASIN"}},
		{Title: "Radio", Provider: "radio", PlaybackTarget: &PlaybackTarget{Provider: "radio", Type: "radio-station", ID: "station"}},
		{Title: "Artist", Provider: "spotify", BrowseTarget: &ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "a", URI: "spotify:artist:a"}},
	} {
		normalized, err := cleanFavorite(item)
		if err != nil || favoriteKey(normalized) == "" {
			t.Errorf("valid provider favorite rejected: %+v %v", item, err)
		}
	}
	if _, err := cleanFavorite(HomeItem{Title: "Resume", ResumeTarget: &ResumeTarget{Provider: "local", MediaID: "x", PositionMS: 7000}}); err == nil {
		t.Fatal("resume must not become favorite with stale seek")
	}
	if _, err := cleanFavorite(HomeItem{Title: "Unsafe", PlaybackTarget: &PlaybackTarget{Provider: "audible", Type: "book", URI: "https://x.example/stream?token=secret"}}); err == nil {
		t.Fatal("temporary signed stream was persisted")
	}
}

func TestFavoritesLocalIndividualTracksHaveIndependentKeys(t *testing.T) {
	first := HomeItem{Title: "Song 1", Provider: "local-library", PlaybackTarget: &PlaybackTarget{
		Provider: "local-library", Type: "local-track", ID: "album-folder", ItemIndex: 0}}
	second := HomeItem{Title: "Song 2", Provider: "local-library", PlaybackTarget: &PlaybackTarget{
		Provider: "local-library", Type: "local-track", ID: "album-folder", ItemIndex: 1}}
	a, b := favoriteKey(first), favoriteKey(second)
	if a == b || a != "local-library|local-track|album-folder#0" || b != "local-library|local-track|album-folder#1" {
		t.Fatalf("local track keys overlap: %q versus %q", a, b)
	}
	if _, err := cleanFavorite(first); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanFavorite(second); err != nil {
		t.Fatal(err)
	}
}

func TestFavoritesParentalProviderFilterDoesNotRevealBlockedKeys(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59",
		BlockedProviders: []string{"spotify"},
	})
	spotifyItem := HomeItem{Title: "Music", Provider: "spotify", PlaybackTarget: &PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:a"}}
	localItem := HomeItem{Title: "Local", Provider: "local-library", PlaybackTarget: &PlaybackTarget{
		Provider: "local-library", Type: "local-folder", ID: "local-a"}}
	for _, item := range []HomeItem{spotifyItem, localItem} {
		body, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ToggleMediaFavorite(favoriteKey(item), string(body)); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Store: db}
	recorder := httptest.NewRecorder()
	api.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/favorites", nil))
	if recorder.Code != http.StatusOK {
		t.Fatal(recorder.Body.String())
	}
	var response struct {
		Items []HomeItem
		Keys  []string
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Items) != 1 || response.Items[0].Provider != "local-library" || len(response.Keys) != 1 ||
		response.Keys[0] != favoriteKey(localItem) {
		t.Fatalf("blocked favorite leaked: %#v", response)
	}
}

func TestFavoriteLocalTrackRestoresIdentityAfterAlbumReorder(t *testing.T) {
	api, folderID := localTestAPI(t)
	album, ok := api.librarySnapshot().Folder(folderID)
	if !ok || len(album.Tracks) == 0 {
		t.Fatal("no local album in test fixture")
	}
	trackID := album.Tracks[0].ID
	first := HomeItem{Title: "Song", Provider: "local-library", PlaybackTarget: &PlaybackTarget{
		Provider: "local-library", Type: "local-track", ID: folderID, ItemIndex: 0, TrackID: trackID}}
	reordered := first
	reordered.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-track",
		ID: folderID, ItemIndex: 99, TrackID: trackID}
	if favoriteKey(first) != favoriteKey(reordered) {
		t.Fatal("track favorite key changed after reordering")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), *reordered.PlaybackTarget); err != nil {
		t.Fatalf("track identity not found after index changed: %v", err)
	}
	status := api.Player.Status()
	if len(status.Queue) != 1 || status.Queue[0].ID != trackID {
		t.Fatalf("favorite selected wrong song: %#v", status.Queue)
	}
	invalid := *reordered.PlaybackTarget
	invalid.TrackID = "missing-track"
	if err := api.ExecutePlaybackTarget(context.Background(), invalid); err == nil {
		t.Fatal("missing favorite track should fail rather than silently play another file")
	}
}
