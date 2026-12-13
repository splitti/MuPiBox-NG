package store

import (
	"testing"
	"time"
)

func TestSpotifyRefreshTokenRoundTripsSeparatelyFromBoxSettings(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.LoadSpotifyRefreshToken(); err != nil || ok {
		t.Fatalf("expected no token initially: ok=%v err=%v", ok, err)
	}
	if err := s.SaveSpotifyRefreshToken("secret-refresh-token"); err != nil {
		t.Fatal(err)
	}
	token, ok, err := s.LoadSpotifyRefreshToken()
	if err != nil || !ok || token != "secret-refresh-token" {
		t.Fatalf("token=%q ok=%v err=%v", token, ok, err)
	}
	// Saving/loading BoxSettings must never touch or expose this token --
	// it deliberately lives outside the object the admin UI round-trips.
	defaults := BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	if _, err := s.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	token, ok, err = s.LoadSpotifyRefreshToken()
	if err != nil || !ok || token != "secret-refresh-token" {
		t.Fatalf("token clobbered by unrelated settings save: token=%q ok=%v err=%v", token, ok, err)
	}
	if err := s.SaveSpotifyOAuthScopes("playlist-read-private user-read-playback-state user-modify-playback-state"); err != nil {
		t.Fatal(err)
	}
	scopes, scopesOK, err := s.LoadSpotifyOAuthScopes()
	if err != nil || !scopesOK || scopes != "playlist-read-private user-read-playback-state user-modify-playback-state" {
		t.Fatalf("scopes=%q ok=%v err=%v", scopes, scopesOK, err)
	}
	if err := s.SaveSpotifyRefreshToken(""); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.LoadSpotifyRefreshToken(); err != nil || ok {
		t.Fatalf("expected token cleared: ok=%v err=%v", ok, err)
	}
	if err := s.SaveSpotifyOAuthScopes(""); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.LoadSpotifyOAuthScopes(); err != nil || ok {
		t.Fatalf("expected scopes cleared: ok=%v err=%v", ok, err)
	}
}

func TestSpotifyContentItemCRUD(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, err := s.InsertSpotifyContentItem(SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "artist", ProviderID: "0vLsqW05dyLvjuKKftAEGA",
		ProviderURI: "spotify:artist:0vLsqW05dyLvjuKKftAEGA", ProviderName: "Die drei ??? Kids",
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.DisplayName != "Die drei ??? Kids" {
		t.Fatalf("expected display_name to default to provider_name, got %q", item.DisplayName)
	}
	items, err := s.ListSpotifyContentItems("spotify-row")
	if err != nil || len(items) != 1 || items[0].ID != item.ID {
		t.Fatalf("list: %#v %v", items, err)
	}
	if err := s.UpdateSpotifyContentItemDisplayName(item.ID, "Die drei Fragezeichen Kids"); err != nil {
		t.Fatal(err)
	}
	items, err = s.ListSpotifyContentItems("spotify-row")
	if err != nil || items[0].DisplayName != "Die drei Fragezeichen Kids" || items[0].ProviderName != "Die drei ??? Kids" {
		t.Fatalf("rename must not touch provider_name: %#v %v", items, err)
	}
	if err := s.DeleteSpotifyContentItem(item.ID); err != nil {
		t.Fatal(err)
	}
	items, err = s.ListSpotifyContentItems("spotify-row")
	if err != nil || len(items) != 0 {
		t.Fatalf("expected empty after delete: %#v %v", items, err)
	}
}

func TestSpotifyContentItemRejectsInvalidInput(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "row", ProviderType: "bogus", ProviderID: "x"}); err == nil {
		t.Fatal("expected rejection of an invalid provider_type")
	}
	if _, err := s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "row", ProviderType: "artist", ProviderID: ""}); err == nil {
		t.Fatal("expected rejection of an empty provider_id")
	}
	if _, err := s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "not an id!", ProviderType: "artist", ProviderID: "x", ProviderName: "x"}); err == nil {
		t.Fatal("expected rejection of an invalid row_id")
	}
}

func TestSpotifyContentItemsSurviveUnrelatedNavigationSave(t *testing.T) {
	// Regression guard for the cascade-wipe hazard: spotify_content_items
	// deliberately has no FK/CASCADE to navigation_nodes because
	// SaveNavigation unconditionally deletes and reinserts the whole table
	// on every save.
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "books", Labels: map[string]string{"de": "Hörbücher"}, Rows: []Row{{ID: "spotify-row", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"}}}}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "spotify-row", ProviderType: "artist", ProviderID: "x", ProviderName: "X"}); err != nil {
		t.Fatal(err)
	}
	// An unrelated re-save of the same navigation tree must not wipe it.
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListSpotifyContentItems("spotify-row")
	if err != nil || len(items) != 1 {
		t.Fatalf("content item lost after unrelated navigation save: %#v %v", items, err)
	}
}

func TestSpotifyCacheFreshAndStale(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, found, _, err := s.GetSpotifyCache("artist", "x"); err != nil || found {
		t.Fatalf("expected no cache entry initially: found=%v err=%v", found, err)
	}
	if err := s.SetSpotifyCache("artist", "x", `{"name":"X"}`, -time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	data, found, stale, err := s.GetSpotifyCache("artist", "x")
	if err != nil || !found || !stale || data != `{"name":"X"}` {
		t.Fatalf("expected a stale-but-present entry: data=%q found=%v stale=%v err=%v", data, found, stale, err)
	}
	if err := s.SetSpotifyCache("artist", "x", `{"name":"X"}`, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, found, stale, err = s.GetSpotifyCache("artist", "x")
	if err != nil || !found || stale {
		t.Fatalf("expected a fresh entry: found=%v stale=%v err=%v", found, stale, err)
	}
}

func TestPurgeSpotifyCacheDropsOldCatalogDataOnly(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, e := range [][2]string{{"album-tracks", "old"}, {"album-tracks", "fresh"}, {"ratelimit", "usage"}, {"settings", "spotify_metadata_source"}} {
		if err := s.SetSpotifyCache(e[0], e[1], "{}", time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	// Age three of them by rewriting fetched_at directly.
	old := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339Nano)
	for _, e := range [][2]string{{"album-tracks", "old"}, {"ratelimit", "usage"}, {"settings", "spotify_metadata_source"}} {
		if _, err := s.db.Exec(`UPDATE spotify_metadata_cache SET fetched_at=? WHERE provider_type=? AND provider_id=?`, old, e[0], e[1]); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.PurgeSpotifyCache(30*24*time.Hour, "ratelimit", "settings")
	if err != nil || n != 1 {
		t.Fatalf("expected exactly the old catalog entry to go, got %d %v", n, err)
	}
	if _, found, _, _ := s.GetSpotifyCache("album-tracks", "old"); found {
		t.Fatal("old catalog data must be purged")
	}
	for _, e := range [][2]string{{"album-tracks", "fresh"}, {"ratelimit", "usage"}, {"settings", "spotify_metadata_source"}} {
		if _, found, _, _ := s.GetSpotifyCache(e[0], e[1]); !found {
			t.Fatalf("%v must be kept", e)
		}
	}
}

func TestSpotifyCachedAlbumTrackLookup(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetSpotifyCache("album-tracks", "album-a", `[{"id":"track-a","uri":"spotify:track:track-a"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSpotifyCache("album-tracks", "album-b", `[{"id":"track-b","uri":"spotify:track:track-b"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	contains, known, err := s.SpotifyCachedAlbumContainsTrack("album-a", "spotify:track:track-a")
	if err != nil || !known || !contains {
		t.Fatalf("album membership: contains=%v known=%v err=%v", contains, known, err)
	}
	if albumID, found, err := s.FindCachedSpotifyAlbumForTrack("spotify:track:track-b"); err != nil || !found || albumID != "album-b" {
		t.Fatalf("track lookup: album=%q found=%v err=%v", albumID, found, err)
	}
	// The same track in multiple cached albums is ambiguous: never
	// invent a context from an arbitrary cache row.
	if err := s.SetSpotifyCache("album-tracks", "album-c", `[{"id":"track-b","uri":"spotify:track:track-b"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if albumID, found, err := s.FindCachedSpotifyAlbumForTrack("spotify:track:track-b"); err != nil || found || albumID != "" {
		t.Fatalf("ambiguous lookup should fail closed: album=%q found=%v err=%v", albumID, found, err)
	}
}
