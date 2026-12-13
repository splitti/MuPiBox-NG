package server

import (
	"context"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

func TestFilteredArtistCollectionShowsAlbumCount(t *testing.T) {
	api, db := phase44TestAPI(t, false)
	nav, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows[0].Collection = true
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api.saveCrawl("artist-1", artistCrawl{Albums: []spotify.CatalogAlbum{{ID: "a1", Name: "Folge 1"}, {ID: "a2", Name: "Folge 2"}, {ID: "a3", Name: "Folge 3"}}, Complete: true, Total: 3, CheckedAt: time.Now()})
	if err = db.ReplaceHiddenSpotifyArtistAlbums("artist-1", []string{"a3"}); err != nil {
		t.Fatal(err)
	}
	rows := api.Home().Categories[0].Rows
	if len(rows) != 1 || len(rows[0].Items) != 1 {
		t.Fatalf("unexpected home %+v", rows)
	}
	item := rows[0].Items[0]
	if item.Subtitle != "2 Medien" {
		t.Fatalf("collection shows %q instead of two albums", item.Subtitle)
	}
	if item.BrowseTarget == nil || item.BrowseTarget.Source != "ninjago-row" {
		t.Fatalf("missing artist source row: %+v", item.BrowseTarget)
	}
}

func TestArtistBrowseRespectsNumericAndAlphabeticalSort(t *testing.T) {
	api, db := phase44TestAPI(t, false)
	api.saveCrawl("artist-1", artistCrawl{Albums: []spotify.CatalogAlbum{
		{ID: "ten", URI: "spotify:album:ten", Name: "Folge 10", ReleaseDate: "2023-01-01"},
		{ID: "two", URI: "spotify:album:two", Name: "Folge 2", ReleaseDate: "2024-01-01"},
		{ID: "one", URI: "spotify:album:one", Name: "Folge 1", ReleaseDate: "2022-01-01"},
	}, Complete: true, Total: 3, CheckedAt: time.Now()})
	nav, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows[0].SortMode = "numeric_asc"
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	target := ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "artist-1", Source: "ninjago-row"}
	ctx := context.WithValue(context.Background(), spotifyBrowseFlagsKey{}, spotifyBrowseFlags{cacheOnly: true})
	resp, err := api.browseProviderContent(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 3 || resp.Items[0].Name != "Folge 1" || resp.Items[1].Name != "Folge 2" || resp.Items[2].Name != "Folge 10" {
		t.Fatalf("numeric sort %+v", resp.Items)
	}
	nav.Categories[0].Rows[0].SortMode = "natural_asc"
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	resp, err = api.browseProviderContent(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 3 || resp.Items[0].Name != "Folge 1" || resp.Items[1].Name != "Folge 2" || resp.Items[2].Name != "Folge 10" {
		t.Fatalf("natural sort %+v", resp.Items)
	}
	nav.Categories[0].Rows[0].SortMode = "date_desc"
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	resp, err = api.browseProviderContent(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Items[0].Name != "Folge 2" || resp.Items[2].Name != "Folge 1" {
		t.Fatalf("release-date sort %+v", resp.Items)
	}
}
