package server

import (
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func phase44TestAPI(t *testing.T, flatten bool) (*API, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	nav := store.Navigation{Categories: []store.Category{{
		ID: "ninjago", Labels: map[string]string{"de": "Lego Ninjago"}, FlattenChildren: flatten,
		Rows: []store.Row{{ID: "ninjago-row", Labels: map[string]string{"de": "Lego Ninjago"}, Provider: "spotify"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "ninjago-row", ProviderType: "artist", ProviderID: "artist-1",
		ProviderURI: "spotify:artist:artist-1", ProviderName: "Lego Ninjago", DisplayName: "Lego Ninjago",
	}); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db}, db
}

func TestPhase44FlattensCachedSpotifyArtistAlbums(t *testing.T) {
	api, _ := phase44TestAPI(t, true)
	api.saveCrawl("artist-1", artistCrawl{
		Albums: []spotify.CatalogAlbum{
			{ID: "a1", URI: "spotify:album:a1", Name: "Staffel 1", ReleaseDate: "2024-01-02", AlbumType: "album"},
			{ID: "a2", URI: "spotify:album:a2", Name: "Staffel 2", ReleaseDate: "2025-01-02", AlbumType: "album"},
		},
		Complete: true, Total: 2, CheckedAt: time.Now(),
	})

	home := api.Home()
	items := home.Categories[0].Rows[0].Items
	if len(items) != 2 {
		t.Fatalf("flattened items=%d want 2: %#v", len(items), items)
	}
	if items[0].Title != "Staffel 1" || items[0].SpotifyPlayURI != "spotify:album:a1" || items[0].Kind != "spotify-album" {
		t.Fatalf("unexpected first flattened item: %#v", items[0])
	}
	if items[1].Title != "Staffel 2" || items[1].SpotifyPlayURI != "spotify:album:a2" {
		t.Fatalf("unexpected second flattened item: %#v", items[1])
	}
}

func TestPhase44FallsBackToParentWhenCacheMissing(t *testing.T) {
	api, _ := phase44TestAPI(t, true)
	home := api.Home()
	items := home.Categories[0].Rows[0].Items
	if len(items) != 1 || items[0].Kind != "spotify-artist" || items[0].SpotifyBrowse == nil {
		t.Fatalf("cache miss must keep normal parent card: %#v", items)
	}
}

func TestPhase44DisabledKeepsParentEvenWithCache(t *testing.T) {
	api, _ := phase44TestAPI(t, false)
	api.saveCrawl("artist-1", artistCrawl{
		Albums:   []spotify.CatalogAlbum{{ID: "a1", URI: "spotify:album:a1", Name: "Staffel 1"}},
		Complete: true, Total: 1, CheckedAt: time.Now(),
	})
	items := api.Home().Categories[0].Rows[0].Items
	if len(items) != 1 || items[0].Kind != "spotify-artist" {
		t.Fatalf("disabled flatten must keep parent: %#v", items)
	}
}

func TestPhase44CtxAlbumWithoutIDUsesLazyResolver(t *testing.T) {
	api, _ := phase44TestAPI(t, true)
	api.saveCtxAlbums("artist-1", ctxAlbums{
		Albums:    []ctxAlbum{{Key: "key-1", Name: "Ohne ID", Cover: "https://example.com/c.jpg", FirstTrack: "spotify:track:t1"}},
		FetchedAt: time.Now(),
	})
	items := api.Home().Categories[0].Rows[0].Items
	if len(items) != 1 || items[0].SpotifyAlbumResolve == nil {
		t.Fatalf("ctx album without ID must carry lazy resolve target: %#v", items)
	}
	if items[0].SpotifyAlbumResolve.ArtistID != "artist-1" || items[0].SpotifyAlbumResolve.Key != "key-1" {
		t.Fatalf("unexpected lazy resolve target: %#v", items[0].SpotifyAlbumResolve)
	}
}

func TestPhase44MultipleRowsNeverFlatten(t *testing.T) {
	api, db := phase44TestAPI(t, true)
	nav, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows = append(nav.Categories[0].Rows, store.Row{
		ID: "second-row", Labels: map[string]string{"de": "Zweites Medium"}, Provider: "resume-list", SourceType: "limit", SourceRef: "5",
	})
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api.saveCrawl("artist-1", artistCrawl{
		Albums:   []spotify.CatalogAlbum{{ID: "a1", URI: "spotify:album:a1", Name: "Staffel 1"}},
		Complete: true, Total: 1, CheckedAt: time.Now(),
	})
	items := api.Home().Categories[0].Rows[0].Items
	if len(items) != 1 || items[0].Kind != "spotify-artist" {
		t.Fatalf("category with multiple rows must keep parent card: %#v", items)
	}
}
