package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func TestLibrarySearchMatchesCachedSpotifyArtistAlbumNamesWithoutFetching(t *testing.T) {
	a, db := radioTestAPI(t)
	enableLibrarySearchTest(t, db)
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "kids", ProviderType: "artist", ProviderID: "benjamin", ProviderName: "Benjamin Blümchen",
		DisplayName: "Benjamin Blümchen",
	}); err != nil {
		t.Fatal(err)
	}
	a.saveCrawl("benjamin", artistCrawl{
		Albums: []spotify.CatalogAlbum{
			{ID: "episode-12", Name: "Folge 12: Benjamin als Feuerwehrmann", URI: "spotify:album:episode-12", ReleaseDate: "2024-01-01"},
			{ID: "episode-36", Name: "Die Gespensterjagd", ReleaseDate: "2025-02-01"},
			{ID: "other", Name: "Im Zoo", ReleaseDate: "2022-01-01"},
		}, Complete: false, Total: 300,
	})
	a.saveCtxAlbums("benjamin", ctxAlbums{Albums: []ctxAlbum{
		{Key: "episode-12", AlbumID: "episode-12", Name: "Folge 12: Benjamin als Feuerwehrmann", ReleaseDate: "2024-01-01"},
		{Key: "unknown-ctx", Name: "Feuerwehrfest", FirstTrack: "spotify:track:t1", ReleaseDate: "2020-01-01"},
	}, FetchedAt: time.Now()})
	get := func(q, source string) []ProviderContentItem {
		t.Helper()
		w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/library/search?q="+q+"&source="+source, "")
		if w.Code != 200 {
			t.Fatalf("%s/%s: %d: %s", q, source, w.Code, w.Body.String())
		}
		var resp struct {
			Items []ProviderContentItem `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Items
	}
	items := get("Feuerwehr", "spotify")
	if len(items) != 2 {
		t.Fatalf("expected album from crawl and unresolved context, got %d: %+v", len(items), items)
	}
	targets := map[string]*PlaybackTarget{}
	for _, item := range items {
		if item.Provider != "spotify" || item.Type != "album" || !strings.Contains(item.Subtitle, "Benjamin") {
			t.Fatalf("unexpected source or subtitle: %+v", item)
		}
		targets[item.DisplayName] = item.PlaybackTarget
	}
	if got := targets["Folge 12: Benjamin als Feuerwehrmann"]; got == nil || got.Type != "spotify-album" || got.URI != "spotify:album:episode-12" {
		t.Fatalf("crawl album must be directly playable: %+v", got)
	}
	if got := targets["Feuerwehrfest"]; got == nil || got.Type != "spotify-album-resolve" || got.Resolve == nil || got.Resolve.ArtistID != "benjamin" || got.Resolve.Key != "unknown-ctx" {
		t.Fatalf("album without ID should use existing resolution flow: %+v", got)
	}
	if list := get("Benjamin", "spotify"); len(list) != 1 || list[0].DisplayName != "Folge 12: Benjamin als Feuerwehrmann" {
		t.Fatalf("artist name may match an album title, but must not flood search with every album: %+v", list)
	}
	if list := get("Feuerwehr", "nas-library"); len(list) != 0 {
		t.Fatalf("Spotify albums leaked into NAS filter: %+v", list)
	}
	if list := get("Feuerwehr", "all"); len(list) != 2 {
		t.Fatalf("all-sources search omitted artist albums: %+v", list)
	}
	db.DeleteSpotifyContentItem("spotify-artist-benjamin")
	if list := get("Feuerwehr", "spotify"); len(list) != 0 {
		t.Fatalf("deleted/unbound artist must not remain searchable: %+v", list)
	}
}

func TestLibrarySearchLargeCachedArtistListIsBoundedWithoutNetwork(t *testing.T) {
	a, db := radioTestAPI(t)
	enableLibrarySearchTest(t, db)
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "kids", ProviderType: "artist", ProviderID: "huge", ProviderName: "Die drei ???"}); err != nil {
		t.Fatal(err)
	}
	albums := make([]spotify.CatalogAlbum, 700)
	for i := range albums {
		albums[i] = spotify.CatalogAlbum{
			ID: fmt.Sprintf("album-%d", i), Name: fmt.Sprintf("Folge %03d - Abenteuer", i),
			ReleaseDate: fmt.Sprintf("2024-%02d-01", i%12+1),
		}
	}
	a.saveCrawl("huge", artistCrawl{Albums: albums, Complete: true, CheckedAt: time.Now()})
	// Even with no Spotify client or Web API, the existing catalog must work.
	for _, q := range []string{"Abenteuer", "Folge"} {
		w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/library/search?q="+q+"&source=spotify", "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
		var result struct {
			Items   []ProviderContentItem `json:"items"`
			Total   int                   `json:"total"`
			Limited bool                  `json:"limited"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Total != 700 || !result.Limited || len(result.Items) != 120 {
			t.Fatalf("%s: expected 700 known albums/120 shown: %+v", q, result)
		}
	}
}
