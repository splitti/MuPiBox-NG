package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

func playlistTestTracks(count int) []spotify.CatalogTrack {
	tracks := make([]spotify.CatalogTrack, count)
	for i := range tracks {
		tracks[i] = spotify.CatalogTrack{
			ID: fmt.Sprintf("t%d", i), URI: fmt.Sprintf("spotify:track:t%d", i),
			Name: fmt.Sprintf("Title %d", i),
		}
	}
	return tracks
}

func TestPlaylistLegacyCacheCompletenessDetection(t *testing.T) {
	for _, v := range []struct {
		size     int
		complete bool
	}{
		{99, true}, {100, false}, {150, true}, {340, true}, {500, false}, {600, true},
	} {
		raw, err := json.Marshal(playlistTestTracks(v.size))
		if err != nil {
			t.Fatal(err)
		}
		l, err := decodePlaylistTrackListing(string(raw))
		if err != nil || l.Complete != v.complete || len(l.Tracks) != v.size {
			t.Fatalf("legacy %d: %+v err %v", v.size, l, err)
		}
	}
}

func TestPlaylistCompleteCacheSurvivesPartialRefreshAndEmbedReads(t *testing.T) {
	f := newSourceFixture(t)
	full := playlistTrackListing{Tracks: playlistTestTracks(340), Complete: true, Source: listFromWebAPI}
	if err := f.api.storePlaylistTrackListing("pl1", full); err != nil {
		t.Fatal(err)
	}
	cut := playlistTrackListing{Tracks: playlistTestTracks(100), Complete: false, Source: listFromEmbed}
	if err := f.api.storePlaylistTrackListing("pl1", cut); err != nil {
		t.Fatal(err)
	}
	// The embed helper is also used for playlist metadata: it must not
	// overwrite any cached full list as a side-effect.
	if _, _, err := f.api.playlistFromEmbed(context.Background(), "pl1"); err != nil {
		t.Fatal(err)
	}
	kept, found, _, err := f.api.loadPlaylistTrackListing("pl1")
	if err != nil || !found || !kept.Complete || len(kept.Tracks) != 340 {
		t.Fatalf("complete list overwritten: %+v found=%v err=%v", kept, found, err)
	}
	children, err := f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl1")
	if err != nil || !children.Complete || len(children.Items) != 340 {
		t.Fatalf("browse lost full list: %v %d %v", err, len(children.Items), children.Complete)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("fresh full cache must use no Spotify Web API calls: %d", f.apiCalls.Load())
	}
}

func TestPlaylistCutEmbedIsMarkedIncompleteAndCachedWithoutAPIBurst(t *testing.T) {
	f := newSourceFixture(t)
	items := make([]string, spotify.EmbedTrackListCap)
	for i := range items {
		items[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":"Title %d","duration":1000}`, i, i)
	}
	html := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"plLong","uri":"spotify:playlist:plLong","name":"Long playlist","trackList":[` +
		strings.Join(items, ",") + `]}}}}}}</script>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()
	f.api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(server.URL)
	f.api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	got, err := f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "plLong")
	if err != nil || got.Complete || len(got.Items) != 100 {
		t.Fatalf("expected 100 potentially incomplete entries: %v len=%d complete=%t", err, len(got.Items), got.Complete)
	}
	listing, found, stale, err := f.api.loadPlaylistTrackListing("plLong")
	if err != nil || !found || stale || listing.Complete || len(listing.Tracks) != 100 {
		t.Fatalf("invalid partial cached representation: %+v %v %v %v", listing, found, stale, err)
	}
	// Exactly one background completion is scheduled by the first browse.
	// Wait for it to finish before the test fixture closes its database.
	deadline := time.Now().Add(4 * time.Second)
	for {
		f.api.bg.mu.Lock()
		pending := len(f.api.bg.tasks)
		f.api.bg.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background completion did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	requests := f.apiCalls.Load()
	if requests != 1 {
		t.Fatalf("expected one background API attempt, got %d", requests)
	}
	for i := 0; i < 3; i++ {
		again, err := f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "plLong")
		if err != nil || again.Complete || len(again.Items) != 100 {
			t.Fatalf("cache access %d: %v", i, err)
		}
	}
	if f.apiCalls.Load() != requests {
		t.Fatal("repeat browse caused API burst despite fresh cache")
	}
}

func TestPlaylistPartialIsUpgradedByCompleteResults(t *testing.T) {
	f := newSourceFixture(t)
	if err := f.api.storePlaylistTrackListing("pl1", playlistTrackListing{
		Tracks: playlistTestTracks(100), Complete: false, Source: listFromEmbed,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.api.storePlaylistTrackListing("pl1", playlistTrackListing{
		Tracks: playlistTestTracks(600), Complete: true, Source: listFromWebAPI,
	}); err != nil {
		t.Fatal(err)
	}
	list, found, _, err := f.api.loadPlaylistTrackListing("pl1")
	if err != nil || !found || !list.Complete || len(list.Tracks) != 600 {
		t.Fatalf("full list was not promoted: %d %+v %v", len(list.Tracks), list, err)
	}
}

func TestPlaylistUnchangedSnapshotAvoidsFullRefetch(t *testing.T) {
	f := newSourceFixture(t)
	var snapshots atomic.Int64
	var pages atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/playlists/pl1" {
			snapshots.Add(1)
			_, _ = w.Write([]byte(`{"snapshot_id":"revision1"}`))
			return
		}
		pages.Add(1)
		http.Error(w, "unexpected page fetch", 500)
	}))
	defer server.Close()
	f.api.SpotifyWebAPI = spotify.NewWebAPIClientWithBaseURL(
		func(context.Context) (string, error) { return "test", nil }, server.URL+"/v1",
	)
	f.api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	existing := playlistTrackListing{
		Tracks: playlistTestTracks(340), Complete: true, Source: listFromWebAPI, SnapshotID: "revision1",
	}
	if err := f.api.storePlaylistTrackListing("pl1", existing); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(existing)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.api.Store.SetSpotifyCache("playlist-tracks", "pl1", string(raw), time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	stale, err := f.api.playlistTrackListingCached(context.Background(), "pl1")
	if err != nil || !stale.Complete || len(stale.Tracks) != 340 {
		t.Fatalf("stale complete list should show immediately: %v %+v", err, stale)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.api.bg.mu.Lock()
		pending := len(f.api.bg.tasks)
		f.api.bg.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("snapshot background check timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	kept, found, staleFlag, err := f.api.loadPlaylistTrackListing("pl1")
	if err != nil || !found || staleFlag || len(kept.Tracks) != 340 || !kept.Complete {
		t.Fatalf("unchanged snapshot did not renew full cache: %+v err=%v", kept, err)
	}
	if snapshots.Load() != 1 || pages.Load() != 0 {
		t.Fatalf("snapshot should replace 7 page requests: snapshots=%d pages=%d", snapshots.Load(), pages.Load())
	}
}

func TestPlaylistIncompleteCacheCanBePreloaded(t *testing.T) {
	f := newSourceFixture(t)
	if f.api.hasCompletePlaylistTracks("pl1") {
		t.Fatal("missing cache marked complete")
	}
	if err := f.api.storePlaylistTrackListing("pl1", playlistTrackListing{
		Tracks: playlistTestTracks(100), Complete: false, Source: listFromEmbed,
	}); err != nil {
		t.Fatal(err)
	}
	if f.api.hasCompletePlaylistTracks("pl1") {
		t.Fatal("partial cache prevents admin preload")
	}
	if err := f.api.storePlaylistTrackListing("pl1", playlistTrackListing{
		Tracks: playlistTestTracks(340), Complete: true, Source: listFromWebAPI,
	}); err != nil {
		t.Fatal(err)
	}
	if !f.api.hasCompletePlaylistTracks("pl1") {
		t.Fatal("completed playlist still queued for preload")
	}
}

// The live 9,916-item test playlist has one blank title among its first
// 100 raw embed positions. Do not mark the remaining 99 as complete.
func TestPlaylist99PlayableFrom100EmbedSlotsIsIncomplete(t *testing.T) {
	f := newSourceFixture(t)
	parts := make([]string, 100)
	for i := range parts {
		name := fmt.Sprintf("Song %d", i)
		if i == 73 {
			name = ""
		}
		parts[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":%q,"duration":1000}`, i, name)
	}
	html := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"plBig","uri":"spotify:playlist:plBig","name":"Playlist","trackList":[` + strings.Join(parts, ",") + `]}}}}}}</script>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()
	f.api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(server.URL)
	f.api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	listing, err := f.api.fetchPlaylistTrackListing(withoutWebAPI(context.Background()), "plBig")
	if err != nil || listing.Complete || len(listing.Tracks) != 99 || listing.Source != listFromEmbed {
		t.Fatalf("raw 100 slots must not be called complete: %d %t %s %v", len(listing.Tracks), listing.Complete, listing.Source, err)
	}
}

// An ordinary user is allowed to play another person's public playlist,
// but the Spotify Web API refuses to enumerate its items in Development Mode.
// Keep the embed preview, report the reason and avoid excessive retries.
func TestForeignSpotifyPlaylist403ReturnsPlayablePreviewAndRestriction(t *testing.T) {
	f := newSourceFixture(t)
	var calls atomic.Int64
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "Forbidden", http.StatusForbidden)
	}))
	defer web.Close()
	f.api.SpotifyWebAPI = spotify.NewWebAPIClientWithBaseURL(func(ctx context.Context) (string, error) {
		return "testing", nil
	}, web.URL)
	f.api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	parts := make([]string, spotify.EmbedTrackListCap)
	for i := range parts {
		parts[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":"Song %d","duration":1000}`, i, i)
	}
	html := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"plPublic","uri":"spotify:playlist:plPublic","name":"Public","trackList":[` + strings.Join(parts, ",") + `]}}}}}}</script>`
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(html))
	}))
	defer embed.Close()
	f.api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(embed.URL)
	f.api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	result, err := f.api.fetchPlaylistTrackListing(spotify.WithBackground(context.Background()), "plPublic")
	if err != nil || result.Complete || result.IncompleteReason != "spotify_restricted" || len(result.Tracks) != 100 {
		t.Fatalf("wrong Spotify restriction fallback: count=%d, complete=%v, reason=%q, err=%v", len(result.Tracks), result.Complete, result.IncompleteReason, err)
	}
	if err := f.api.storePlaylistTrackListing("plPublic", result); err != nil {
		t.Fatal(err)
	}
	loaded, found, stale, err := f.api.loadPlaylistTrackListing("plPublic")
	if err != nil || !found || stale || loaded.IncompleteReason != "spotify_restricted" || len(loaded.Tracks) != 100 {
		t.Fatalf("restricted cache not retained: %#v, found=%v, stale=%v, err=%v", loaded, found, stale, err)
	}
	children, err := f.api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "spotify", Type: "playlist", ID: "plPublic"})
	if err != nil || children.Complete || children.IncompleteReason != "spotify_restricted" || len(children.Items) != 100 {
		t.Fatalf("generic browse lost Spotify 403 reason: %#v, err=%v", children, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("preview should not retry forbidden API: %d requests", calls.Load())
	}
}
