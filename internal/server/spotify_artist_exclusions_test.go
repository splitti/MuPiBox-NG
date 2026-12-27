package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func TestArtistReleasesAPIAndBrowseFiltering(t *testing.T) {
	api, db := phase44TestAPI(t, true)
	api.saveCrawl("artist-1", artistCrawl{
		Albums: []spotify.CatalogAlbum{
			{ID: "a1", URI: "spotify:album:a1", Name: "Folge Eins", ReleaseDate: "2024-01-01", AlbumType: "album"},
			{ID: "a2", URI: "spotify:album:a2", Name: "Titelsong", ReleaseDate: "2025-01-01", AlbumType: "single"},
		}, Complete: true, Total: 2, CheckedAt: time.Now(),
	})
	handler := api.Handler()
	r := ttsRequest(t, handler, http.MethodGet, "/api/admin/spotify/artist/artist-1/releases", "")
	if r.Code != http.StatusOK {
		t.Fatalf("get status=%d %s", r.Code, r.Body.String())
	}
	var initial struct {
		Items []spotifyArtistRelease `json:"items"`
		Total int                    `json:"total"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Total != 2 || len(initial.Items) != 2 || initial.Items[1].AlbumType != "single" {
		t.Fatalf("releases %#v", initial)
	}
	invalid := ttsRequest(t, handler, http.MethodPut, "/api/admin/spotify/artist/artist-1/releases", `{}`)
	if invalid.Code != 400 {
		t.Fatalf("missing payload accepted: %d", invalid.Code)
	}
	put := ttsRequest(t, handler, http.MethodPut, "/api/admin/spotify/artist/artist-1/releases", `{"excluded":["a2"]}`)
	if put.Code != 200 {
		t.Fatalf("save=%d %s", put.Code, put.Body.String())
	}
	hidden, err := db.HiddenSpotifyArtistAlbums("artist-1")
	if err != nil || !hidden["a2"] {
		t.Fatalf("not persisted: %v %v", hidden, err)
	}
	items := api.Home().Categories[0].Rows[0].Items
	if len(items) != 1 || items[0].Title != "Folge Eins" {
		t.Fatalf("flatten still includes excluded item: %#v", items)
	}
	ctx := context.WithValue(context.Background(), spotifyBrowseFlagsKey{}, spotifyBrowseFlags{cacheOnly: true})
	children, err := api.spotifyChildren(ctx, spotify.ResourceArtist, "artist-1")
	if err != nil || len(children.Items) != 1 || children.Items[0].ProviderID != "a1" {
		t.Fatalf("browse filtering: %#v %v", children, err)
	}
	if hits := api.cachedSpotifyArtistAlbumHits("Titelsong", nil); len(hits) != 0 {
		t.Fatalf("hidden album in search: %#v", hits)
	}
	reloaded := ttsRequest(t, handler, http.MethodGet, "/api/admin/spotify/artist/artist-1/releases", "")
	var state struct {
		Items []spotifyArtistRelease `json:"items"`
	}
	if err := json.Unmarshal(reloaded.Body.Bytes(), &state); err != nil || !state.Items[1].Hidden {
		t.Fatalf("reload missing filter: %s %v", reloaded.Body.String(), err)
	}
	// A context album may initially lack an ID. Hide it by the stable context
	// key, then learn the ID without exposing it again.
	api.saveCtxAlbums("artist-1", ctxAlbums{Albums: []ctxAlbum{{Key: "ctxkey", Name: "Neu", FirstTrack: "spotify:track:t1"}}, FetchedAt: time.Now()})
	if r := ttsRequest(t, handler, http.MethodPut, "/api/admin/spotify/artist/artist-1/releases", `{"excluded":["ctx-ctxkey"]}`); r.Code != 200 {
		t.Fatalf("hide context album: %s", r.Body.String())
	}
	c, _ := api.loadCtxAlbums("artist-1")
	if got := api.ctxAlbumChildren("artist-1", c); len(got) != 0 {
		t.Fatalf("context album visible: %#v", got)
	}
	c.Albums[0].AlbumID = "a3"
	api.saveCtxAlbums("artist-1", c)
	if got := api.ctxAlbumChildren("artist-1", c); len(got) != 0 {
		t.Fatalf("resolved hidden album visible: %#v", got)
	}
	// The context grouping key changes when Spotify later supplies a real
	// album ID. Persisting a secondary title/year key keeps the choice.
	c.Albums[0].AlbumID = ""
	c.Albums[0].ReleaseDate = "year:2025 month:1 day:1"
	api.saveCtxAlbums("artist-1", c)
	titleKey := artistReleaseNameKey("Neu", c.Albums[0].ReleaseDate)
	if err := db.ReplaceHiddenSpotifyArtistAlbums("artist-1", []string{"ctx-ctxkey", titleKey}); err != nil {
		t.Fatal(err)
	}
	c.Albums[0].Key = "a3"
	c.Albums[0].AlbumID = "a3"
	api.saveCtxAlbums("artist-1", c)
	if got := api.ctxAlbumChildren("artist-1", c); len(got) != 0 {
		t.Fatalf("changing context key exposed disabled release: %#v", got)
	}
	api.saveCrawl("artist-1", artistCrawl{Albums: []spotify.CatalogAlbum{{ID: "a3", Name: "Neu", ReleaseDate: "2025-01-01"}}, Complete: true, Total: 1, CheckedAt: time.Now()})
	if kids, err := api.spotifyChildren(ctx, spotify.ResourceArtist, "artist-1"); err != nil || len(kids.Items) != 0 {
		t.Fatalf("cross-source title/year key failed: %#v %v", kids, err)
	}

}

func TestNestedMixedCollectionBrowsableThroughAllLayers(t *testing.T) {
	api, db := phase44TestAPI(t, false)
	nav, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows = append(nav.Categories[0].Rows,
		store.Row{ID: "nemo", Labels: map[string]string{"de": "Nemo"}, Provider: "spotify"},
		store.Row{ID: "nemos", Labels: map[string]string{"de": "Nemos Abenteuer"}, Provider: "mixed-collection", SourceType: "rows", SourceRef: `["nemo"]`, Collection: true},
		store.Row{ID: "disney", Labels: map[string]string{"de": "Disney"}, Provider: "mixed-collection", SourceType: "rows", SourceRef: `["nemos"]`, Collection: true},
	)
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "nemo", ProviderType: "album", ProviderID: "a1", ProviderName: "Findet Nemo"}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	if len(home.Categories[0].Rows) != 2 {
		t.Fatalf("mixed child leaked to home: %#v", home.Categories[0].Rows)
	}
	disney := api.collectionChildren("disney")
	if len(disney.Items) != 1 || disney.Items[0].Title != "Nemos Abenteuer" || disney.Items[0].BrowseTarget == nil || disney.Items[0].BrowseTarget.Provider != "collection" {
		t.Fatalf("nested not navigable: %#v", disney)
	}
	child := api.collectionChildren("nemos")
	if len(child.Items) != 1 || child.Items[0].SpotifyPlayURI != "spotify:album:a1" {
		t.Fatalf("leaf not playable: %#v", child)
	}
	generic, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "collection", Type: "collection", ID: "disney"})
	if err != nil || len(generic.Items) != 1 || generic.Items[0].BrowseTarget == nil || generic.Items[0].BrowseTarget.Provider != "collection" {
		t.Fatalf("generic navigate: %#v %v", generic, err)
	}
}

func TestSpotifyOnlySelectedAlbumsDoesNotCrawlOrExposeFutureSingles(t *testing.T) {
	api, db := phase44TestAPI(t, true)
	api.saveCrawl("artist-1", artistCrawl{Albums: []spotify.CatalogAlbum{
		{ID: "a1", Name: "Selected Album", URI: "spotify:album:a1", ReleaseDate: "2024-01-01", AlbumType: "album"},
		{ID: "a2", Name: "Unselected Single", URI: "spotify:album:a2", ReleaseDate: "2025-01-01", AlbumType: "single"},
	}, Complete: false, Total: 180, CheckedAt: time.Now()})
	keys := []string{spotifyOnlySelectedMarker, spotifyAlbumAllowPrefix + "a1", spotifyAlbumAllowPrefix + artistReleaseNameKey("Selected Album", "2024-01-01")}
	if err := db.ReplaceHiddenSpotifyArtistAlbums("artist-1", keys); err != nil {
		t.Fatal(err)
	}
	for _, flags := range []spotifyBrowseFlags{{cacheOnly: true}, {cacheOnly: false, loadMore: true, knownCount: 1}} {
		ctx := context.WithValue(context.Background(), spotifyBrowseFlagsKey{}, flags)
		kids, err := api.spotifyChildren(ctx, spotify.ResourceArtist, "artist-1")
		if err != nil || len(kids.Items) != 1 || kids.Items[0].ProviderID != "a1" || !kids.Complete || kids.Total != 1 {
			t.Fatalf("allowlist browse must be complete, flag=%+v result=%+v error=%v", flags, kids, err)
		}
	}
	api.saveCrawl("artist-1", artistCrawl{Albums: []spotify.CatalogAlbum{
		{ID: "a1", Name: "Selected Album", URI: "spotify:album:a1", ReleaseDate: "2024-01-01"},
		{ID: "a3", Name: "New Future Single", URI: "spotify:album:a3", ReleaseDate: "2026-01-01"},
	}, Complete: false, Total: 181, CheckedAt: time.Now()})
	ctx := context.WithValue(context.Background(), spotifyBrowseFlagsKey{}, spotifyBrowseFlags{cacheOnly: true})
	kids, err := api.spotifyChildren(ctx, spotify.ResourceArtist, "artist-1")
	if err != nil || len(kids.Items) != 1 || kids.Items[0].ProviderID != "a1" {
		t.Fatalf("unselected future album leaked: %+v %v", kids, err)
	}
}

func TestSpotifyOnlySelectedAlbumWorksWithContextKeysAndBackups(t *testing.T) {
	api, db := phase44TestAPI(t, true)
	date := "year:2025 month:1 day:1"
	api.saveCtxAlbums("artist-1", ctxAlbums{Albums: []ctxAlbum{
		{Key: "key1", Name: "Chosen Album", ReleaseDate: date, FirstTrack: "spotify:track:t1"},
		{Key: "key2", Name: "New Single", ReleaseDate: date, FirstTrack: "spotify:track:t2"},
	}, FetchedAt: time.Now()})
	if err := db.ReplaceHiddenSpotifyArtistAlbums("artist-1", []string{spotifyOnlySelectedMarker, "allow:ctx-key1", "allow:" + artistReleaseNameKey("Chosen Album", date)}); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), spotifyBrowseFlagsKey{}, spotifyBrowseFlags{cacheOnly: true})
	kids, err := api.spotifyChildren(ctx, spotify.ResourceArtist, "artist-1")
	if err != nil || len(kids.Items) != 1 || kids.Items[0].ProviderID != "ctx-key1" || !kids.Complete {
		t.Fatalf("context allowlist lost: %+v %v", kids, err)
	}
}
