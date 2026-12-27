package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type fakeSyncCatalog struct{ fail bool }

func (f fakeSyncCatalog) ListSyncPlaylists(context.Context) ([]spotify.CatalogPlaylist, error) {
	return []spotify.CatalogPlaylist{{ID: "one", Name: "MuPiBox-Hörspiele"}, {ID: "two", Name: "MuPiBox Musik"}, {ID: "other", Name: "MuPiBoxes"}}, nil
}
func (f fakeSyncCatalog) SyncPlaylistItems(_ context.Context, id string) ([]spotify.SyncPlaylistItem, int, error) {
	if f.fail && id == "two" {
		return nil, 0, errors.New("partial failure")
	}
	return []spotify.SyncPlaylistItem{{Type: "track", Album: spotify.CatalogAlbum{ID: "album1", Name: "Album"}}, {Type: "track", Album: spotify.CatalogAlbum{ID: "album1", Name: "Album"}}}, 3, nil
}
func TestSmartSyncCompleteAndDeduplicated(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{Prefix: "MuPiBox", ImportAlbums: true}
	items, report, e := collectSmartSync(context.Background(), fakeSyncCatalog{}, cfg)
	if e != nil || len(items) != 1 || len(report) != 2 || report[0].Items != 3 || items[0].ProviderID != "album1" {
		t.Fatal(items, report, e)
	}
	items, report, e = collectSmartSync(context.Background(), fakeSyncCatalog{fail: true}, cfg)
	if e == nil || items != nil || report != nil {
		t.Fatal("partial result accepted", items, report, e)
	}
	cfg.ImportAlbums = false
	items, _, e = collectSmartSync(context.Background(), fakeSyncCatalog{}, cfg)
	if e != nil || len(items) != 2 || items[0].ProviderType != "playlist" {
		t.Fatal(items, e)
	}
}

func TestSmartSyncCategoryAndExplicitSourceSafety(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{Prefix: "MuPiBox", RowID: "music", AudiobookRowID: "audio"}
	if got := syncDestination(spotify.CatalogPlaylist{Name: "MuPiBox-Hörspiele"}, cfg); got != "audio" {
		t.Fatal(got)
	}
	if got := syncDestination(spotify.CatalogPlaylist{Name: "MuPiBox-Hörspiele", Description: "[mupibox:category=music]"}, cfg); got != "music" {
		t.Fatal(got)
	}
	cfg.ExplicitIDs = "missing"
	items, _, e := collectSmartSync(context.Background(), fakeSyncCatalog{}, cfg)
	if e == nil || items != nil {
		t.Fatal("unavailable explicit playlist accepted")
	}
}

func (f fakeSyncCatalog) GetAlbum(_ context.Context, id string) (spotify.CatalogAlbum, error) {
	if f.fail {
		return spotify.CatalogAlbum{}, errors.New("unavailable album")
	}
	return spotify.CatalogAlbum{ID: id, Name: "Pinned " + id}, nil
}
func (f fakeSyncCatalog) SyncArtistAlbums(_ context.Context, id, groups string) ([]spotify.CatalogAlbum, error) {
	if f.fail {
		return nil, errors.New("incomplete artist")
	}
	return []spotify.CatalogAlbum{{ID: "third", Name: "Third", ReleaseDate: "2020"}, {ID: "first", Name: "First", ReleaseDate: "2000"}, {ID: "second", Name: "Second", ReleaseDate: "2010"}}, nil
}
func TestSmartSyncSubscriptionsRangeAndFailure(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{Prefix: "No matching prefix", RowID: "music", PinnedAlbums: "pin", ArtistSubscriptions: "artist album 2-3 third"}
	items, reports, e := collectSmartSync(context.Background(), fakeSyncCatalog{}, cfg)
	if e != nil || len(reports) != 0 || len(items) != 2 || items[0].ProviderID != "pin" || items[1].ProviderID != "second" {
		t.Fatal(items, reports, e)
	}
	items, reports, e = collectSmartSync(context.Background(), fakeSyncCatalog{fail: true}, cfg)
	if e == nil || items != nil || reports != nil {
		t.Fatal("partial subscriptions accepted")
	}
}

func TestSmartSyncEpisodePromotion(t *testing.T) {
	ep := spotify.SyncPlaylistItem{Type: "episode", ID: "e1", Name: "Episode 1", Show: spotify.CatalogShow{ID: "s1", Name: "Show"}}
	for _, tc := range []struct{ description, kind, id string }{{"", "show", "s1"}, {"[MUPIBOX:EPISODE-ONLY]", "episode", "e1"}} {
		k, id, _, _, e := syncPlaylistSelection(ep, spotify.CatalogPlaylist{Description: tc.description})
		if e != nil || k != tc.kind || id != tc.id {
			t.Fatal(k, id, e)
		}
	}
	ep.Show.ID = ""
	if _, _, _, _, e := syncPlaylistSelection(ep, spotify.CatalogPlaylist{}); e == nil {
		t.Fatal("missing show accepted")
	}
	track := spotify.SyncPlaylistItem{Type: "track", ID: "t1", Name: "Song", Album: spotify.CatalogAlbum{ID: "a1", Name: "Album"}}
	k, id, _, _, e := syncPlaylistSelection(track, spotify.CatalogPlaylist{Description: "[mupibox:episode-only]"})
	if e != nil || k != "track" || id != "t1" {
		t.Fatal(k, id, e)
	}
}

type goneCatalog struct{ fakeSyncCatalog }

func (g goneCatalog) GetAlbum(ctx context.Context, id string) (spotify.CatalogAlbum, error) {
	switch id {
	case "gone":
		return spotify.CatalogAlbum{}, &spotify.WebAPIStatusError{StatusCode: 404}
	case "broken":
		return spotify.CatalogAlbum{}, &spotify.WebAPIStatusError{StatusCode: 502}
	}
	return g.fakeSyncCatalog.GetAlbum(ctx, id)
}

func TestSmartSyncMissingSourceKeepsTheOthers(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{Prefix: "MuPiBox", ImportAlbums: true, PinnedAlbums: "gone kept", ExplicitIDs: "vanished"}
	items, _, sources, e := collectSmartSyncSources(context.Background(), goneCatalog{}, cfg)
	if e != nil || len(items) != 2 {
		t.Fatal(items, e)
	}
	if strings.Join(sources.Missing, " ") != "album:gone playlist:vanished" {
		t.Fatal(sources.Missing)
	}
	// Playlists found by the name rule belong to one subscription.
	if got := strings.Join(sources.Origin["album:album1"], " "); got != "prefix" {
		t.Fatal(got)
	}
	cfg.PinnedAlbums = "broken"
	if _, _, _, e = collectSmartSyncSources(context.Background(), goneCatalog{}, cfg); e == nil {
		t.Fatal("a server error counted as missing")
	}
}
