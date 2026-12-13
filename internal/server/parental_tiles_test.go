package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestTileBudgetPlaybackAndPersistence(t *testing.T) {
	a, folder := localTestAPI(t)
	a.Store = parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	now := time.Now()
	id := tileQuotaKey("folder", folder)
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Tiles[id] = store.TileBudget{Kind: "folder", Ref: folder, Title: "Books", Minutes: 1, Day: parentalDayKey(now), Used: 58}
	})
	target := PlaybackTarget{Type: "local-folder", ID: folder}
	if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	a.accountAndEnforceTiles(context.Background(), now, 2)
	if got := a.Player.Status().State; got != "paused" {
		t.Fatalf("expected quota pause, got %s", got)
	}
	if err := a.ExecutePlaybackTarget(context.Background(), target); !errors.Is(err, errTileLimit) {
		t.Fatalf("expected quota rejection, got %v", err)
	}
	if err := a.checkTargetTiles(PlaybackTarget{Type: "local-folder", ID: "other"}); err != nil {
		t.Fatal(err)
	}
	fresh := &API{Store: a.Store}
	if !tileKeysBlocked(fresh.parentalRuntimeSnapshot(), map[string]bool{id: true}, now) {
		t.Fatal("exhausted tile not persisted")
	}
	if tileKeysBlocked(fresh.parentalRuntimeSnapshot(), map[string]bool{id: true}, now.AddDate(0, 0, 1)) {
		t.Fatal("quota did not reset next day")
	}
	if _, err := a.changeTileBudget(tileInput{ID: id, Profile: "box", Action: "free"}, now); err != nil {
		t.Fatal(err)
	}
	if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
}

func TestTileBudgetConfiguredChoice(t *testing.T) {
	a, _ := homeCacheTestAPI(t)
	choices := a.availableTileBudgets()
	if len(choices) != 1 {
		t.Fatalf("expected one radio choice, got %#v", choices)
	}
	now := time.Now()
	minutes := 20
	for id, choice := range choices {
		if choice.Kind != "radio" {
			t.Fatalf("unexpected choice %#v", choice)
		}
		views, err := a.changeTileBudget(tileInput{ID: id, Profile: "box", Action: "limit", Minutes: &minutes}, now)
		if err != nil || len(views) != 1 || views[0].Limit != 20 {
			t.Fatalf("save failed: %#v %v", views, err)
		}
	}
	if _, err := a.changeTileBudget(tileInput{ID: "forged", Profile: "box", Action: "limit", Minutes: &minutes}, now); err == nil {
		t.Fatal("unconfigured tile accepted")
	}
}

func TestTileBudgetProfileSeparation(t *testing.T) {
	now := time.Now()
	id := tileQuotaKey("radio", "station")
	r := store.ParentalRuntimeState{ActiveProfile: "first", Profiles: map[string]store.ParentalProfile{
		"first":  {Tiles: map[string]store.TileBudget{id: {Minutes: 1, Day: parentalDayKey(now), Used: 60}}},
		"second": {},
	}}
	keys := map[string]bool{id: true}
	if !tileKeysBlocked(r, keys, now) {
		t.Fatal("profile limit ignored")
	}
	r.ActiveProfile = "second"
	if tileKeysBlocked(r, keys, now) {
		t.Fatal("profile limit leaked")
	}
	r.Tiles = map[string]store.TileBudget{id: {Minutes: 1, Day: parentalDayKey(now), Used: 60}}
	if !tileKeysBlocked(r, keys, now) {
		t.Fatal("box limit ignored")
	}
}

func TestTileBudgetCountdownAndWarning(t *testing.T) {
	now := time.Now()
	day := parentalDayKey(now)
	id := tileQuotaKey("radio", "station")
	r := store.NormalizeParentalRuntime(store.ParentalRuntimeState{ActiveProfile: "first", Profiles: map[string]store.ParentalProfile{
		"first": {Name: "first", Tiles: map[string]store.TileBudget{id: {Minutes: 2, Day: day, Used: 65}}},
	}, Tiles: map[string]store.TileBudget{id: {Minutes: 3, Day: day, Used: 100}}})
	if left := effectiveTileRemaining(r, now)[id]; left != 55 {
		t.Fatal(left)
	}
	p := r.Profiles["first"]
	keys := map[string]bool{id: true}
	if !collectTileWarnings(p.Tiles, keys, day) || collectTileWarnings(p.Tiles, keys, day) {
		t.Fatal("warning must fire once")
	}
	b := p.Tiles[id]
	b.Extension = 1
	b.Used = 130
	p.Tiles[id] = b
	if !collectTileWarnings(p.Tiles, keys, day) {
		t.Fatal("extension did not rearm warning")
	}
	b = p.Tiles[id]
	b.Free = true
	p.Tiles[id] = b
	if left := effectiveTileRemaining(r, now)[id]; left != 80 {
		t.Fatal(left)
	}
	if collectTileWarnings(p.Tiles, keys, day) {
		t.Fatal("free tile warned")
	}
	if left := effectiveTileRemaining(r, now.AddDate(0, 0, 1))[id]; left != 120 {
		t.Fatal(left)
	}
	r.AllowUntil = now.Add(time.Hour).Format(time.RFC3339)
	if len(effectiveTileRemaining(r, now)) != 0 {
		t.Fatal("override did not hide remaining limits")
	}
}

func TestSpotifyArtistQuotaMatchesCachedAlbum(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})}
	artist := "spotify:artist:artist1"
	key := tileQuotaKey("spotify", artist)
	now := time.Now()
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Tiles[key] = store.TileBudget{Kind: "spotify", Ref: artist, Minutes: 1, Day: parentalDayKey(now), Used: 60}
	})
	if err := a.Store.SetSpotifyCache("artist-albums", "artist1", `[{"id":"album1","name":"Album"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	choice, ok := tileChoice(HomeItem{Title: "Artist", BrowseTarget: &ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "artist1"}})
	if !ok || choice.Ref != artist {
		t.Fatalf("choice %+v %v", choice, ok)
	}
	if e := a.checkTargetTiles(PlaybackTarget{Type: "spotify-album", ID: "album1"}); !errors.Is(e, errTileLimit) {
		t.Fatal(e)
	}
	if e := a.checkTargetTiles(PlaybackTarget{Type: "spotify-album", ID: "album2"}); e != nil {
		t.Fatal(e)
	}
}
func TestMusicAssistantExactTrackQuota(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})}
	uri := "library://track/123"
	key := tileQuotaKey("ma-track", uri)
	now := time.Now()
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Tiles[key] = store.TileBudget{Kind: "ma-track", Ref: uri, Minutes: 1, Day: parentalDayKey(now), Used: 60}
	})
	choice, ok := tileChoice(HomeItem{Title: "Track", PlaybackTarget: &PlaybackTarget{Provider: "music-assistant", Type: "track", URI: uri}})
	if !ok || choice.Ref != uri {
		t.Fatal(choice, ok)
	}
	if e := a.checkTargetTiles(PlaybackTarget{Provider: "music-assistant", Type: "track", URI: uri}); !errors.Is(e, errTileLimit) {
		t.Fatal(e)
	}
	if e := a.checkTargetTiles(PlaybackTarget{Provider: "music-assistant", Type: "track", URI: "library://track/456"}); e != nil {
		t.Fatal(e)
	}
}

func TestMusicAssistantContextQuotaIdentity(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})}
	now := time.Now()
	album := "library://album/1"
	artist := "library://artist/2"
	playlist := "library://playlist/3"
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		for _, uri := range []string{album, artist, playlist} {
			r.Tiles[tileQuotaKey("ma-context", uri)] = store.TileBudget{Kind: "ma-context", Ref: uri, Minutes: 1, Day: parentalDayKey(now), Used: 60}
		}
	})
	for _, tc := range []struct{ kind, uri string }{{"album", album}, {"artist", artist}, {"playlist", playlist}} {
		item := HomeItem{Title: tc.kind, BrowseTarget: &ContentBrowseTarget{Provider: "music-assistant", Type: tc.kind, URI: tc.uri}}
		choice, ok := tileChoice(item)
		if !ok || choice.Kind != "ma-context" || choice.Ref != tc.uri {
			t.Fatal(choice, ok)
		}
		if e := a.checkTargetTiles(PlaybackTarget{Provider: "music-assistant", Type: tc.kind, URI: tc.uri}); !errors.Is(e, errTileLimit) {
			t.Fatal(e)
		}
	}
	var q maQueueItemIdentity
	if e := json.Unmarshal([]byte(`{"media_item":{"uri":"library://track/4","album":{"uri":"library://album/1"},"artists":[{"uri":"library://artist/2"}]},"origin":{"container":{"uri":"library://playlist/3","media_type":"playlist"}}}`), &q); e != nil {
		t.Fatal(e)
	}
	keys := map[string]bool{}
	maQueueItemTileKeys(keys, &q)
	for _, uri := range []string{album, artist, playlist} {
		if !keys[tileQuotaKey("ma-context", uri)] {
			t.Fatal("missing", uri)
		}
	}
	// Identical titles or track IDs are not a playlist attribution.
	q.Origin = nil
	keys = map[string]bool{}
	maQueueItemTileKeys(keys, &q)
	if keys[tileQuotaKey("ma-context", playlist)] {
		t.Fatal("playlist inferred from membership")
	}
}
