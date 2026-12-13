package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"mupibox/internal/store"
)

func randomTestSetup(t *testing.T) (*API, *store.Store) {
	t.Helper()
	api, _ := localBrowseFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: store.ServiceSettings{RandomPlayback: store.RandomPlaybackSettings{Enabled: true, Providers: []string{"local-library"}}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	nav := store.Navigation{Categories: []store.Category{{ID: "audio", Labels: map[string]string{"de": "Hörspiele"}, Rows: []store.Row{
		{ID: "random", Provider: "random-playback", Labels: map[string]string{"de": "Überraschung"}},
		{ID: "app", Provider: "games", Labels: map[string]string{"de": "Spiele"}},
		{ID: "album", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf", Labels: map[string]string{"de": "Das Dorf"}},
	}}}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api.Store = db
	return api, db
}

func TestRandomPlaybackOnlyAudioFromConfiguredSources(t *testing.T) {
	api, db := randomTestSetup(t)
	home := api.Home()
	if len(home.Categories) != 1 {
		t.Fatalf("categories=%d", len(home.Categories))
	}
	var launcher *HomeItem
	for _, row := range home.Categories[0].Rows {
		for _, item := range row.Items {
			if item.Provider == "random-playback" {
				copy := item
				launcher = &copy
			}
		}
	}
	if launcher == nil || launcher.Kind != "random-playback-app" || launcher.PlaybackTarget == nil || launcher.PlaybackTarget.Type != "random-playback" {
		t.Fatalf("missing playable random app: %#v", launcher)
	}
	if launcher.Cover != "/admin/icons/providers/random-playback.png" {
		t.Fatalf("cover=%q", launcher.Cover)
	}
	for i := 0; i < 12; i++ {
		target, err := api.resolveRandomPlaybackTarget(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if target.Type != "local-folder" || target.Provider != "local-library" {
			t.Fatalf("unexpected target: %#v", target)
		}
		if target.ID == "" {
			t.Fatal("missing target ID")
		}
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Services.RandomPlayback.Providers = []string{"spotify"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := api.resolveRandomPlaybackTarget(context.Background()); !errors.Is(err, errRandomEmpty) {
		t.Fatalf("expected empty, got %v", err)
	}
	settings.Services.RandomPlayback.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.randomPlaybackItemsForRow(HomeRowConfig{ID: "random"}); len(got) > 0 {
		t.Fatal("disabled app should be hidden")
	}
}

func TestRandomPlaybackRejectsAppsAndUnknownProviders(t *testing.T) {
	allow := map[string]bool{"local-library": true, "spotify": true, "gallery": true, "games": true}
	parental := store.ParentalControlSettings{}
	for _, tc := range []struct{ provider, typ string }{
		{"gallery", "gallery-app"}, {"games", "games-app"}, {"spotify", "gallery-app"},
		{"local-library", "piano-app"}, {"local-library", "random-playback"},
		{"spotify", "random-playback"}, {"spotify", "spotify-artist"},
	} {
		if randomCandidate(&PlaybackTarget{Provider: tc.provider, Type: tc.typ, ID: "foo"}, tc.provider, allow, parental) {
			t.Fatalf("unsafe target %s/%s", tc.provider, tc.typ)
		}
	}
	if !randomCandidate(&PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: "spotify:album:test"}, "spotify", allow, parental) {
		t.Fatal("valid album rejected")
	}
}

func TestRandomPlaybackSettingValidation(t *testing.T) {
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	cfg.Services.RandomPlayback.Enabled = true
	cfg.Services.RandomPlayback.Providers = nil
	if err := store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("enabled random playback requires at least one provider")
	}
	cfg.Services.RandomPlayback.Providers = []string{"gallery"}
	if err := store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("gallery must never be selectable")
	}
	cfg.Services.RandomPlayback.Providers = []string{"spotify", "spotify"}
	if err := store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("duplicate providers must fail")
	}
	cfg.Services.RandomPlayback.Providers = []string{"spotify", "nas-library"}
	if err := store.ValidateBoxSettings(cfg); err != nil {
		t.Fatalf("valid providers: %v", err)
	}
}

func TestRandomPlaybackCategoryAllowlistAndSingleLocalTrack(t *testing.T) {
	api, db := randomTestSetup(t)
	cfg, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Services.RandomPlayback.Categories = []string{"not-the-audio-category"}
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = api.resolveRandomPlaybackTarget(context.Background()); !errors.Is(err, errRandomEmpty) {
		t.Fatalf("category filter bypassed: %v", err)
	}
	cfg.Services.RandomPlayback.Categories = []string{"audio"}
	cfg.Services.RandomPlayback.TracksPerAlbum = "one"
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		target, err := api.resolveRandomPlaybackTarget(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if target.Type != "local-track" || target.ID == "" || target.ItemIndex < 0 {
			t.Fatalf("single mode should select a verified local item, got %+v", target)
		}
		folder, found := api.librarySnapshot().Folder(target.ID)
		if !found || target.ItemIndex >= len(folder.Tracks) {
			t.Fatalf("out-of-range selected item: %+v", target)
		}
	}
}

func TestRandomSingleSpotifyAlbumUsesExistingTrackCache(t *testing.T) {
	api, db := randomTestSetup(t)
	if err := db.SetSpotifyCache("album-tracks", "album1", `[{"uri":"spotify:track:music1"},{"uri":"spotify:track:music2"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		target, ok := api.singleRandomAlbumTrack(PlaybackTarget{Provider: "spotify", Type: "spotify-album", ID: "album1"})
		if !ok || target.Type != "spotify-track" || target.ContextURI != "" {
			t.Fatalf("single mode did not produce standalone Spotify track: %+v ok=%t", target, ok)
		}
		if target.URI != "spotify:track:music1" && target.URI != "spotify:track:music2" {
			t.Fatalf("unknown track chosen: %+v", target)
		}
	}
	if _, ok := api.singleRandomAlbumTrack(PlaybackTarget{Provider: "spotify", Type: "spotify-album", ID: "noncached"}); ok {
		t.Fatal("single mode must not invent an album track without catalog data")
	}
}

func TestRandomPlaybackCategoryAndTrackModeValidation(t *testing.T) {
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	cfg.Services.RandomPlayback.TracksPerAlbum = "single"
	if err := store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("unsupported tracks_per_album allowed")
	}
	cfg.Services.RandomPlayback.TracksPerAlbum = "one"
	cfg.Services.RandomPlayback.Categories = []string{"music", "music"}
	if err := store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("duplicate category allowed")
	}
	cfg.Services.RandomPlayback.Categories = []string{"music"}
	if err := store.ValidateBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
}
