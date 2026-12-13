package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationsSettingsNavigationAndProgress(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defaults := BoxSettings{Language: "de", AdminLanguage: "de", TTS: TTSSettings{Enabled: true, Language: "de", Provider: "offline"}, Power: PowerSettings{IdleShutdownMinutes: 30}, Audio: AudioSettings{StartupVolume: 25, MaxVolume: 60}, Display: DisplaySettings{IdleOffMinutes: 5, Brightness: 80}, Theme: "modern-dark"}
	got, err := s.EnsureBoxSettings(defaults)
	if err != nil || got.Audio.MaxVolume != 60 {
		t.Fatalf("settings: %#v %v", got, err)
	}
	got.Audio.MaxVolume = 70
	if err = s.SaveBoxSettings(got); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadBoxSettings()
	if err != nil || !ok || got.Audio.MaxVolume != 70 {
		t.Fatalf("saved settings: %#v %v", got, err)
	}

	nav := Navigation{Categories: []Category{{ID: "books", Labels: map[string]string{"de": "Hörbücher", "en": "Audiobooks"}, Rows: []Row{{ID: "local-books", Labels: map[string]string{"de": "Lokal"}, Provider: "spotify", SourceType: "artist", SourceRef: "spotify:artist:example"}}}}}
	if err = s.EnsureNavigation(nav); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadNavigation()
	if err != nil || len(loaded.Categories) != 1 || len(loaded.Categories[0].Rows) != 1 || loaded.Categories[0].Rows[0].SourceType != "artist" || loaded.Categories[0].Rows[0].SourceRef != "spotify:artist:example" {
		t.Fatalf("navigation: %#v %v", loaded, err)
	}

	p := Progress{Provider: "spotify", AccountID: "box-account", MediaID: "episode-1", PositionMS: 21600000, DurationMS: 82800000, ContextID: "spotify:album:a1", Title: "Episode 1", Subtitle: "Artist", Cover: "https://example.invalid/a.jpg", ContextTitle: "Album A"}
	if err = s.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	pg, ok, err := s.LoadProgress("spotify", "box-account", "episode-1")
	if err != nil || !ok || pg.PositionMS != 21600000 || pg.ContextID != "spotify:album:a1" || pg.Title != "Episode 1" || pg.ContextTitle != "Album A" || pg.Cover == "" {
		t.Fatalf("progress: %#v %v", pg, err)
	}
	if err = s.SaveProgress(Progress{Provider: "radio", MediaID: "live", PositionMS: 1000}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err = s.LoadProgress("radio", "", "live"); err != nil || ok {
		t.Fatal("radio progress must not be stored")
	}
	older := time.Now().UTC().Add(-time.Hour)
	newer := time.Now().UTC()
	if err = s.SaveProgress(Progress{Provider: "local", MediaID: "old", ContextID: "folder-old", PositionMS: 5000, UpdatedAt: older}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveProgress(Progress{Provider: "local", MediaID: "new", ContextID: "folder-new", PositionMS: 6000, UpdatedAt: newer}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveProgress(Progress{Provider: "local", MediaID: "short", ContextID: "folder-short", PositionMS: 1500, UpdatedAt: newer.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveProgress(Progress{Provider: "local", MediaID: "done", ContextID: "folder-done", PositionMS: 7000, Completed: true}); err != nil {
		t.Fatal(err)
	}
	recent, err := s.ListRecentProgress(10)
	if err != nil || len(recent) != 4 || recent[0].MediaID != "short" {
		t.Fatalf("recent progress: %#v %v", recent, err)
	}
	if err = s.SaveProgress(Progress{Provider: "audible", MediaID: "book-1", PositionMS: 9000}); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteProgressByProvider("audible"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err = s.LoadProgress("audible", "", "book-1"); err != nil || ok {
		t.Fatal("provider progress delete failed")
	}
}

func TestSnapshotAndRestore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	if err = s.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveProgress(Progress{Provider: "local", MediaID: "story", PositionMS: 12345}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveNavigation(Navigation{Categories: []Category{{
		ID: "flat", Labels: map[string]string{"de": "Direkt"}, FlattenChildren: true,
		Rows: []Row{{ID: "artist", Labels: map[string]string{"de": "Künstler"}, Provider: "spotify", SortMode: "alpha_desc"}},
	}}}); err != nil {
		t.Fatal(err)
	}

	// One row each for spotify_content_items, radio_stations,
	// external_content_items and rfid_bindings -- these four tables
	// predate RestoreSnapshot's table list and were silently dropped by a
	// restore (MuPiBox-NG review finding DB-001) until this test/fix.
	spotifyItem, err := s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "artist", ProviderType: "album", ProviderID: "album1", ProviderURI: "spotify:album:album1", ProviderName: "Album One"})
	if err != nil {
		t.Fatal(err)
	}
	station, err := s.InsertRadioStation("artist", RadioStation{Name: "Kinderradio", StreamURL: "https://example.invalid/stream"})
	if err != nil {
		t.Fatal(err)
	}
	external, err := s.InsertExternalContentItem(ExternalContentItem{RowID: "artist", Provider: "jellyfin", MediaType: "album", ProviderID: "ext1", ProviderURI: "jellyfin:album:ext1", Name: "External Album"})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := s.CreateRFIDBinding("", "AABBCCDD", "local-folder", "/music/kids")
	if err != nil {
		t.Fatal(err)
	}

	snapshot := filepath.Join(dir, "snapshot.db")
	if err = s.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	settings.Audio.MaxVolume = 25
	settings.Audio.StartupVolume = 20
	if err = s.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	// Delete all four rows after the snapshot but before restore, so the
	// restore assertions below prove RestoreSnapshot actually brings the
	// data back rather than merely leaving it untouched.
	if err = s.DeleteSpotifyContentItem(spotifyItem.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteRadioStation(station.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteExternalContentItem(external.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteRFIDBinding(binding.ID); err != nil {
		t.Fatal(err)
	}

	if err = s.RestoreSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	restored, ok, err := s.LoadBoxSettings()
	if err != nil || !ok || restored.Audio.MaxVolume != 60 {
		t.Fatalf("restored settings: %#v ok=%v err=%v", restored, ok, err)
	}
	progress, ok, err := s.LoadProgress("local", "", "story")
	if err != nil || !ok || progress.PositionMS != 12345 {
		t.Fatalf("restored progress: %#v ok=%v err=%v", progress, ok, err)
	}
	nav, err := s.LoadNavigation()
	if err != nil || len(nav.Categories) != 1 || !nav.Categories[0].FlattenChildren {
		t.Fatalf("restored navigation flatten flag: %#v err=%v", nav, err)
	}
	if got := nav.Categories[0].Rows[0].SortMode; got != "alpha_desc" {
		t.Fatalf("restored navigation sort mode=%q want alpha_desc", got)
	}

	gotSpotify, ok, err := s.GetSpotifyContentItemByID(spotifyItem.ID)
	if err != nil || !ok || gotSpotify.ProviderURI != spotifyItem.ProviderURI || gotSpotify.RowID != "artist" {
		t.Fatalf("restored spotify content item: %#v ok=%v err=%v", gotSpotify, ok, err)
	}
	gotStation, ok, err := s.GetRadioStationByID(station.ID)
	if err != nil || !ok || gotStation.StreamURL != station.StreamURL || gotStation.RowID != "artist" {
		t.Fatalf("restored radio station: %#v ok=%v err=%v", gotStation, ok, err)
	}
	gotExternal, ok, err := s.GetExternalContentItem(external.ID)
	if err != nil || !ok || gotExternal.ProviderURI != external.ProviderURI || gotExternal.RowID != "artist" {
		t.Fatalf("restored external content item: %#v ok=%v err=%v", gotExternal, ok, err)
	}
	gotBinding, err := s.GetRFIDBindingByID(binding.ID)
	if err != nil || gotBinding.TargetID != binding.TargetID || gotBinding.TagUID != binding.TagUID {
		t.Fatalf("restored rfid binding: %#v err=%v", gotBinding, err)
	}
}

func TestValidation(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 70, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	if err = s.SaveBoxSettings(bad); err == nil {
		t.Fatal("invalid settings accepted")
	}
	invalidWiFi := BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80, UISize: "normal"}, WiFi: WiFiSettings{PrimaryInterface: "wlan0", DisabledInterfaces: []string{"wlan0"}}, Theme: "modern-dark"}
	if err = s.SaveBoxSettings(invalidWiFi); err == nil {
		t.Fatal("disabled primary Wi-Fi adapter accepted")
	}
	if err = s.SaveNavigation(Navigation{Categories: []Category{{ID: "bad id", Labels: map[string]string{"de": "Bad"}}}}); err == nil {
		t.Fatal("invalid navigation accepted")
	}
	if err = s.SaveNavigation(Navigation{Categories: []Category{{ID: "books", Labels: map[string]string{"de": "Bücher"}, Rows: []Row{{ID: "escape", Labels: map[string]string{"de": "Escape"}, Provider: "local-library", SourceType: "path", SourceRef: "../private"}}}}}); err == nil {
		t.Fatal("escaping local path accepted")
	}
	if err = s.SaveNavigation(Navigation{Categories: []Category{{ID: "resume", Labels: map[string]string{"de": "Weiterhören"}, Rows: []Row{{ID: "resume-list", Labels: map[string]string{"de": "Zuletzt gehört"}, Provider: "resume-list", SourceType: "limit", SourceRef: "101"}}}}}); err == nil {
		t.Fatal("resume limit above 100 accepted")
	}
}

// TestPlayerArtworkBackgroundDefaultsOff (Phase 11 round, FINAL PLAYER UX
// POLISH §9): a genuinely new box (nothing set yet) must never opt into
// the artwork-background effect on its own -- Go's own bool zero-value
// (false) already is "off", so NormalizeBoxSettings must leave an
// explicit false alone and never flip it, and a settings struct built
// without mentioning the field at all must also come out false.
func TestPlayerArtworkBackgroundDefaultsOff(t *testing.T) {
	fresh := NormalizeBoxSettings(BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark"})
	if fresh.Display.PlayerArtworkBackground || fresh.Display.PlayerArtworkBackgroundStyle != "off" {
		t.Fatalf("expected artwork background to default off, got enabled=%v style=%q", fresh.Display.PlayerArtworkBackground, fresh.Display.PlayerArtworkBackgroundStyle)
	}
	explicitOff := NormalizeBoxSettings(BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark", Display: DisplaySettings{PlayerArtworkBackground: false}})
	if explicitOff.Display.PlayerArtworkBackground || explicitOff.Display.PlayerArtworkBackgroundStyle != "off" {
		t.Fatalf("expected explicit legacy false to stay off, got %#v", explicitOff.Display)
	}
	legacyOn := NormalizeBoxSettings(BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark", Display: DisplaySettings{PlayerArtworkBackground: true}})
	if !legacyOn.Display.PlayerArtworkBackground || legacyOn.Display.PlayerArtworkBackgroundStyle != "dark" {
		t.Fatalf("expected legacy true to migrate to dark, got %#v", legacyOn.Display)
	}
	for _, style := range []string{"auto", "dark", "light"} {
		v := NormalizeBoxSettings(BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark", Display: DisplaySettings{PlayerArtworkBackgroundStyle: style}})
		if !v.Display.PlayerArtworkBackground || v.Display.PlayerArtworkBackgroundStyle != style {
			t.Fatalf("expected style %q enabled and preserved, got %#v", style, v.Display)
		}
	}
}

func TestAdminLanguageDefaultsToEnglish(t *testing.T) {
	fresh := NormalizeBoxSettings(BoxSettings{Language: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if fresh.AdminLanguage != "en" {
		t.Fatalf("expected fresh admin language en, got %q", fresh.AdminLanguage)
	}
}

// A fresh box starts in Auto mode and uses the highest-maturity public
// binary release; no GitHub/private-repository access is required on an
// installed device.
func TestUpdateSettingsDefaultToPublicReleaseSource(t *testing.T) {
	fresh := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if fresh.Update.Channel != "auto" {
		t.Fatalf("expected default channel auto, got %q", fresh.Update.Channel)
	}
	if fresh.Update.ManifestSource != "https://releases.mupibox.de/manifest.json" {
		t.Fatalf("unexpected default manifest source %q", fresh.Update.ManifestSource)
	}
	if err := ValidateBoxSettings(fresh); err != nil {
		t.Fatal(err)
	}
}

func TestDisplayUISizeDefaultsAndValidation(t *testing.T) {
	fresh := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if fresh.Display.UISize != "large" {
		t.Fatalf("expected fresh UI size large (user-visible Normal), got %q", fresh.Display.UISize)
	}
	for _, size := range []string{"normal", "large", "xlarge"} {
		fresh.Display.UISize = size
		if err := ValidateBoxSettings(fresh); err != nil {
			t.Fatalf("ui_size=%q must validate: %v", size, err)
		}
	}
	fresh.Display.UISize = "huge"
	if err := ValidateBoxSettings(fresh); err == nil {
		t.Fatal("invalid ui_size accepted")
	}
}

func TestUpdateSettingsValidation(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	base.Update.Channel = "nightly"
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("expected an error for an invalid update channel")
	}
	base.Update.Channel = "alpha"
	base.Update.ManifestSource = "ftp://example.com/manifest.json"
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("expected an error for a manifest source that isn't https:// or file://")
	}
	base.Update.ManifestSource = "file:///opt/manifest.json"
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatalf("expected a file:// manifest source to be accepted, got: %v", err)
	}
}

func TestLegacyMuPiHATAudioImpliesMuPiHATEnabled(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: MuPiHATSettings{Enabled: false, AudioEnabled: true},
	})
	if !settings.MuPiHAT.Enabled {
		t.Fatal("legacy MuPiHAT audio=true must migrate to the single MuPiHAT enabled switch")
	}
	if !settings.MuPiHAT.AudioEnabled {
		t.Fatal("migration must preserve the existing MuPiHAT audio selection")
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func TestNewAdminSettingsAreNormalizedAndValidated(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if settings.WiFi.IPv4.Mode != "dhcp" || settings.Samba.Mode != "password" || settings.Samba.ShareName != "MuPiBox" || len(settings.MuPiHAT.Profiles) != 4 || settings.MuPiHAT.BatteryIconStyle != "modern" || settings.System.PerformanceMode != "balanced" || settings.Player.VisualizerStyle != "off" || settings.Player.VisualizerIntensity != "normal" || settings.Player.VisualizerPlacement != "cover" {
		t.Fatalf("new settings were not normalized: %#v", settings)
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	settings.WiFi.IPv4 = IPv4Settings{Mode: "static", Interface: "wlan0", Address: "not-an-address", Gateway: "192.168.1.1"}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid static address accepted")
	}
}

func TestCoverLaunchAnimationSettingDefaultValidationAndPersistence(t *testing.T) {
	base := BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}
	normalized := NormalizeBoxSettings(base)
	if normalized.Player.CoverLaunchAnimation != "on" {
		t.Fatalf("legacy Player zoom must default on: %q", normalized.Player.CoverLaunchAnimation)
	}
	if err := ValidateBoxSettings(normalized); err != nil {
		t.Fatal(err)
	}
	normalized.Player.CoverLaunchAnimation = "off"
	normalized = NormalizeBoxSettings(normalized)
	if normalized.Player.CoverLaunchAnimation != "off" {
		t.Fatal("explicitly disabled animation got reset")
	}
	if err := ValidateBoxSettings(normalized); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveBoxSettings(normalized); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || saved.Player.CoverLaunchAnimation != "off" {
		t.Fatalf("setting did not survive restart/DB save: %q %v", saved.Player.CoverLaunchAnimation, err)
	}
	saved.Player.CoverLaunchAnimation = "on"
	if err := db.SaveBoxSettings(saved); err != nil {
		t.Fatal(err)
	}
	saved, ok, err = db.LoadBoxSettings()
	if err != nil || !ok || saved.Player.CoverLaunchAnimation != "on" {
		t.Fatalf("re-enabled setting not persisted: %#v %v", saved.Player, err)
	}
	saved.Player.CoverLaunchAnimation = "invalid"
	if err := ValidateBoxSettings(saved); err == nil {
		t.Fatal("invalid player cover zoom setting accepted")
	}
}

func TestPlayerVisualizerValidation(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	for _, style := range []string{"off", "auto", "bars", "wave", "dots", "pulse", "retro-peak", "fog", "fireflies", "aurora", "particle-orb"} {
		settings.Player.VisualizerStyle = style
		for _, intensity := range []string{"calm", "normal", "lively"} {
			settings.Player.VisualizerIntensity = intensity
			if err := ValidateBoxSettings(settings); err != nil {
				t.Fatalf("visualizer style=%q intensity=%q must be accepted: %v", style, intensity, err)
			}
		}
	}
	for _, placement := range []string{"full", "cover", "controls"} {
		settings.Player.VisualizerPlacement = placement
		if err := ValidateBoxSettings(settings); err != nil {
			t.Fatalf("visualizer placement=%q must be accepted: %v", placement, err)
		}
	}
	settings.Player.VisualizerPlacement = "nowhere"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid player visualizer placement accepted")
	}
	settings.Player.VisualizerPlacement = "cover"
	settings.Player.VisualizerStyle = "fft-magic"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid player visualizer style accepted")
	}
	settings.Player.VisualizerStyle = "bars"
	settings.Player.VisualizerIntensity = "extreme"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid player visualizer intensity accepted")
	}
}

func TestMuPiHATBatteryIconStyleValidation(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	for _, style := range []string{"modern", "round", "retro"} {
		settings.MuPiHAT.BatteryIconStyle = style
		if err := ValidateBoxSettings(settings); err != nil {
			t.Fatalf("battery_icon_style=%q must be accepted: %v", style, err)
		}
	}
	settings.MuPiHAT.BatteryIconStyle = "fancy"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid battery_icon_style accepted")
	}
}

func TestSDOverclockValidation(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	for _, ok := range []int{0, 75, 100} {
		settings.System.SDOverclockMHz = ok
		if err := ValidateBoxSettings(settings); err != nil {
			t.Fatalf("sd_overclock_mhz=%d must be accepted: %v", ok, err)
		}
	}
	for _, bad := range []int{-1, 50, 125, 208} {
		settings.System.SDOverclockMHz = bad
		if err := ValidateBoxSettings(settings); err == nil {
			t.Fatalf("sd_overclock_mhz=%d must be rejected", bad)
		}
	}
}

// TestContentDisplaySettings covers ROADMAP.md §15.1/§15.2's global-default
// + per-media-type-override display-mode configuration: normalization
// defaults, validation of both the global mode and override entries, and
// ResolveMode's inherit/override/fallback resolution.
func TestContentDisplaySettings(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if settings.ContentDisplay.Mode != "vertical" {
		t.Fatalf("expected default content_display.mode 'vertical', got %q", settings.ContentDisplay.Mode)
	}
	if settings.ContentDisplay.Overrides == nil {
		t.Fatal("expected non-nil Overrides map after normalization")
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("normalized defaults must validate: %v", err)
	}

	settings.ContentDisplay.Mode = "coverflow"
	settings.ContentDisplay.Overrides = map[string]string{
		"playlists":     "vertical",
		"local_folders": "horizontal",
		"albums":        "inherit",
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("valid overrides rejected: %v", err)
	}
	if got := settings.ContentDisplay.ResolveMode("playlists"); got != "vertical" {
		t.Fatalf("ResolveMode(playlists) = %q, want vertical (explicit override)", got)
	}
	if got := settings.ContentDisplay.ResolveMode("albums"); got != "coverflow" {
		t.Fatalf("ResolveMode(albums) = %q, want coverflow (inherit falls back to global)", got)
	}
	if got := settings.ContentDisplay.ResolveMode("radio"); got != "coverflow" {
		t.Fatalf("ResolveMode(radio) = %q, want coverflow (no override set falls back to global)", got)
	}
	if got := settings.ContentDisplay.ResolveMode("podcasts"); got != "coverflow" {
		t.Fatalf("ResolveMode(podcasts) = %q, want coverflow (unset override falls back to global)", got)
	}

	settings.ContentDisplay.Mode = "diagonal"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid global content_display.mode accepted")
	}
	settings.ContentDisplay.Mode = "vertical"

	settings.ContentDisplay.Overrides = map[string]string{"artist_albums": "sideways"}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid override mode accepted")
	}

	settings.ContentDisplay.Overrides = map[string]string{"not_a_media_type": "vertical"}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("unknown override media type accepted")
	}
}

func TestNavigationCategorySortDefaultsToAlphaAscAndRoundTrips(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nav := Navigation{Categories: []Category{
		{ID: "default-sort", Labels: map[string]string{"de": "Standard"}},
		{ID: "manual-sort", Labels: map[string]string{"de": "Manuell"}, SortMode: "manual"},
		{ID: "desc-sort", Labels: map[string]string{"de": "Absteigend"}, SortMode: "alpha_desc"},
	}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if got.Categories[0].SortMode != "alpha_asc" {
		t.Fatalf("default category sort=%q want alpha_asc", got.Categories[0].SortMode)
	}
	if got.Categories[1].SortMode != "manual" || got.Categories[2].SortMode != "alpha_desc" {
		t.Fatalf("category sort modes did not round-trip: %#v", got.Categories)
	}

	bad := Navigation{Categories: []Category{{ID: "bad-sort", Labels: map[string]string{"de": "Bad"}, SortMode: "date_desc"}}}
	if err := ValidateNavigation(bad); err == nil {
		t.Fatal("invalid category sort mode accepted")
	}
}

func TestNavigationFlattenChildrenRoundTripsAndDefaultsOff(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nav := Navigation{Categories: []Category{{
		ID: "flat", Labels: map[string]string{"de": "Direkt"}, FlattenChildren: true,
		Rows: []Row{{ID: "artist", Labels: map[string]string{"de": "Künstler"}, Provider: "spotify", SourceType: "artist", SourceRef: "abc"}},
	}, {
		ID: "normal", Labels: map[string]string{"de": "Normal"},
	}}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Categories) != 2 {
		t.Fatalf("categories=%d want 2", len(got.Categories))
	}
	if !got.Categories[0].FlattenChildren {
		t.Fatal("flatten_children=true did not round-trip")
	}
	if got.Categories[1].FlattenChildren {
		t.Fatal("omitted flatten_children must remain false")
	}
}

func TestNavigationDisplayModeRoundTripsAndDefaultsToInherit(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nav := Navigation{Categories: []Category{{
		ID: "series", Labels: map[string]string{"de": "Serien"},
		Rows: []Row{
			{ID: "ninjago", Labels: map[string]string{"de": "Ninjago"}, Provider: "spotify", DisplayMode: "vertical"},
			{ID: "other", Labels: map[string]string{"de": "Andere"}, Provider: "spotify"},
		},
	}}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	rows := got.Categories[0].Rows
	if rows[0].DisplayMode != "vertical" {
		t.Fatalf("display_mode=%q want vertical", rows[0].DisplayMode)
	}
	if rows[1].DisplayMode != "inherit" {
		t.Fatalf("default display_mode=%q want inherit", rows[1].DisplayMode)
	}
	bad := nav
	bad.Categories[0].Rows[0].DisplayMode = "diagonal"
	if err := ValidateNavigation(bad); err == nil {
		t.Fatal("invalid media display_mode accepted")
	}
}

func TestAppBackgroundSettings(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
	})
	if base.Display.AppBackgroundSource != "theme" {
		t.Fatalf("default app background source=%q, want theme", base.Display.AppBackgroundSource)
	}
	if base.Display.AppBackgroundAdjustment != 0 {
		t.Fatalf("default app background adjustment=%d, want neutral 0", base.Display.AppBackgroundAdjustment)
	}
	if base.Display.AppBackgroundDim != 0 {
		t.Fatalf("legacy app background dim=%d, want 0 after normalization", base.Display.AppBackgroundDim)
	}
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatalf("default settings invalid: %v", err)
	}

	library := base
	library.Display.AppBackgroundSource = "library"
	library.Display.AppBackgroundID = "gallery-0123456789abcdef"
	library.Display.AppBackgroundAdjustment = 0
	library = NormalizeBoxSettings(library)
	if library.Display.AppBackgroundAdjustment != 0 {
		t.Fatalf("explicit neutral adjustment was changed to %d", library.Display.AppBackgroundAdjustment)
	}
	if err := ValidateBoxSettings(library); err != nil {
		t.Fatalf("valid library background rejected: %v", err)
	}

	invalidID := library
	invalidID.Display.AppBackgroundID = "penguin-family"
	if err := ValidateBoxSettings(invalidID); err == nil {
		t.Fatal("invalid library background id should be rejected")
	}

	invalidAdjustment := base
	invalidAdjustment.Display.AppBackgroundAdjustment = 81
	if err := ValidateBoxSettings(invalidAdjustment); err == nil {
		t.Fatal("app background adjustment >80 should be rejected")
	}

	legacy := base
	legacy.Display.AppBackgroundDim = 35
	legacy.Display.AppBackgroundAdjustment = 0
	legacy = NormalizeBoxSettings(legacy)
	if legacy.Display.AppBackgroundAdjustment != -35 || legacy.Display.AppBackgroundDim != 0 {
		t.Fatalf("legacy dim migration failed: adjustment=%d legacy_dim=%d", legacy.Display.AppBackgroundAdjustment, legacy.Display.AppBackgroundDim)
	}

	custom := base
	custom.Display.AppBackgroundSource = "custom"
	custom.Display.AppBackgroundID = "gallery-0123456789abcdef"
	custom = NormalizeBoxSettings(custom)
	if custom.Display.AppBackgroundID != "" {
		t.Fatalf("non-library background retained id %q", custom.Display.AppBackgroundID)
	}
}

func TestCustomThemeSettings(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})
	if base.CustomTheme.Version != 2 || base.CustomTheme.Font != "dejavu-sans" || base.CustomTheme.RadiusPercent != 100 || base.CustomTheme.StatusOpacityPct != 82 || base.CustomTheme.StatusBorderWidth != 1 || base.CustomTheme.BorderWidth != 1 ||
		base.CustomTheme.StatusAccent != "#F59ACA" || base.CustomTheme.StatusShape != "edge" || base.CustomTheme.StatusShadow != "soft" {
		t.Fatalf("unexpected custom theme defaults: %#v", base.CustomTheme)
	}
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatalf("default custom theme invalid: %v", err)
	}

	legacy := base
	legacy.CustomTheme.Version = 0
	legacy.CustomTheme.StatusBorderWidth = 0
	legacy = NormalizeBoxSettings(legacy)
	if legacy.CustomTheme.Version != 2 || legacy.CustomTheme.StatusBorderWidth != 1 || legacy.CustomTheme.StatusAccent != "#F59ACA" || legacy.CustomTheme.StatusShape != "edge" || legacy.CustomTheme.StatusShadow != "soft" {
		t.Fatalf("legacy custom theme migration failed: %#v", legacy.CustomTheme)
	}

	v1 := base
	v1.CustomTheme.Version = 1
	v1.CustomTheme.StatusAccent = ""
	v1.CustomTheme.StatusShape = ""
	v1.CustomTheme.StatusShadow = ""
	v1 = NormalizeBoxSettings(v1)
	if v1.CustomTheme.Version != 2 || v1.CustomTheme.StatusAccent != "#F59ACA" || v1.CustomTheme.StatusShape != "edge" || v1.CustomTheme.StatusShadow != "soft" {
		t.Fatalf("v1 custom theme migration failed: %#v", v1.CustomTheme)
	}

	oldBlue := base
	oldBlue.CustomTheme = CustomThemeSettings{Version: 1, Accent: "#3366FF", StatusBorderWidth: 2}
	oldBlue = NormalizeBoxSettings(oldBlue)
	if oldBlue.CustomTheme.StatusAccent != "#3366FF" || oldBlue.CustomTheme.StatusBorderWidth != 2 {
		t.Fatalf("v1 custom theme must keep its own accent for the status bar: %#v", oldBlue.CustomTheme)
	}

	custom := base
	custom.Theme = "custom"
	custom.CustomTheme.Background = "#102030"
	custom.CustomTheme.Status = "#203040"
	custom.CustomTheme.StatusAccent = "#33CCAA"
	custom.CustomTheme.StatusShape = "floating"
	custom.CustomTheme.StatusShadow = "glow"
	custom.CustomTheme.Panel = "#304050"
	custom.CustomTheme.Card = "#405060"
	custom.CustomTheme.Text = "#F0F0F0"
	custom.CustomTheme.Muted = "#A0A0A0"
	custom.CustomTheme.Heading = "#FFFFFF"
	custom.CustomTheme.Accent = "#FF66AA"
	custom.CustomTheme.Accent2 = "#66CCFF"
	custom.CustomTheme.Line = "#708090"
	custom.CustomTheme.Font = "great-vibes"
	custom.CustomTheme.RadiusPercent = 0
	custom.CustomTheme.StatusOpacityPct = 0
	custom.CustomTheme.StatusBorderWidth = 0
	custom.CustomTheme.BorderWidth = 0
	custom = NormalizeBoxSettings(custom)
	if custom.CustomTheme.RadiusPercent != 0 || custom.CustomTheme.StatusOpacityPct != 0 || custom.CustomTheme.StatusBorderWidth != 0 || custom.CustomTheme.BorderWidth != 0 {
		t.Fatalf("explicit transparent/square/borderless custom theme was changed: %#v", custom.CustomTheme)
	}
	if err := ValidateBoxSettings(custom); err != nil {
		t.Fatalf("valid custom theme rejected: %v", err)
	}
	inactiveAgain := custom
	inactiveAgain.Theme = "modern-dark"
	inactiveAgain = NormalizeBoxSettings(inactiveAgain)
	if inactiveAgain.CustomTheme.RadiusPercent != 0 || inactiveAgain.CustomTheme.StatusOpacityPct != 0 || inactiveAgain.CustomTheme.StatusBorderWidth != 0 || inactiveAgain.CustomTheme.BorderWidth != 0 {
		t.Fatalf("custom theme choices were lost while inactive: %#v", inactiveAgain.CustomTheme)
	}

	badColor := custom
	badColor.CustomTheme.Accent = "pink"
	if err := ValidateBoxSettings(badColor); err == nil {
		t.Fatal("invalid custom theme color should be rejected")
	}
	badFont := custom
	badFont.CustomTheme.Font = "comic-sans"
	if err := ValidateBoxSettings(badFont); err == nil {
		t.Fatal("unsupported custom theme font should be rejected")
	}
	badRadius := custom
	badRadius.CustomTheme.RadiusPercent = 201
	if err := ValidateBoxSettings(badRadius); err == nil {
		t.Fatal("custom theme radius >200 should be rejected")
	}
	badOpacity := custom
	badOpacity.CustomTheme.StatusOpacityPct = 101
	if err := ValidateBoxSettings(badOpacity); err == nil {
		t.Fatal("custom theme status opacity >100 should be rejected")
	}
	badStatusBorder := custom
	badStatusBorder.CustomTheme.StatusBorderWidth = 5
	if err := ValidateBoxSettings(badStatusBorder); err == nil {
		t.Fatal("custom theme status border >4 should be rejected")
	}
	iconsShape := custom
	iconsShape.CustomTheme.StatusShape = "icons"
	if err := ValidateBoxSettings(iconsShape); err != nil {
		t.Fatalf("icons-only custom theme status shape should be valid: %v", err)
	}
	badShape := custom
	badShape.CustomTheme.StatusShape = "pill"
	if err := ValidateBoxSettings(badShape); err == nil {
		t.Fatal("unsupported custom theme status shape should be rejected")
	}
	badShadow := custom
	badShadow.CustomTheme.StatusShadow = "huge"
	if err := ValidateBoxSettings(badShadow); err == nil {
		t.Fatal("unsupported custom theme status shadow should be rejected")
	}
}

func TestSplashDesignerModeIsValid(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       DisplaySettings{Brightness: 80, SplashMode: "designer"},
		Theme:         "modern-dark",
	})
	if settings.Display.SplashMode != "designer" {
		t.Fatalf("splash mode=%q, want designer", settings.Display.SplashMode)
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("designer splash mode rejected: %v", err)
	}

	settings.Display.SplashMode = "invalid"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid splash mode should be rejected")
	}
}

func TestNormalizeBluetoothDeviceNames(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark",
		Bluetooth: BluetoothSettings{Enabled: true, DeviceNames: map[string]string{
			"aa:bb:cc:dd:ee:ff": "  Ollis Telefon  ",
			"invalid":           "Ignored",
			"11:22:33:44:55:66": "   ",
		}},
	})
	if got := settings.Bluetooth.DeviceNames["AA:BB:CC:DD:EE:FF"]; got != "Ollis Telefon" {
		t.Fatalf("normalized Bluetooth name=%q", got)
	}
	if len(settings.Bluetooth.DeviceNames) != 1 {
		t.Fatalf("unexpected normalized Bluetooth names %#v", settings.Bluetooth.DeviceNames)
	}
}

func TestNormalizeSendspinServiceDefaults(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: ServiceSettings{Sendspin: SendspinServiceSettings{Enabled: true, PlayerName: "  Kinderzimmer  "}},
	})
	if settings.Services.Sendspin.PlayerName != "Kinderzimmer" {
		t.Fatalf("player name=%q", settings.Services.Sendspin.PlayerName)
	}
	if settings.Services.Sendspin.PreferredCodec != "pcm" || settings.Services.Sendspin.BufferMS != 150 {
		t.Fatalf("unexpected Sendspin defaults %#v", settings.Services.Sendspin)
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeOutputTargetDefaultsLocal(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	})
	if settings.Output.TargetID != "local" {
		t.Fatalf("default output target=%q", settings.Output.TargetID)
	}
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("valid Bluetooth target rejected: %v", err)
	}
	settings.Output.TargetID = "unsupported:anything"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("expected unsupported output target to be rejected")
	}
}

func TestMuPiHATNormalizesPowerLEDPreset(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		MuPiHAT: MuPiHATSettings{Enabled: true},
	})
	if settings.Buttons.PowerLED.Pin != 13 || !settings.Buttons.PowerLED.Enabled {
		t.Fatalf("expected MuPiHAT+ J15 power LED preset on GPIO13, got %#v", settings.Buttons.PowerLED)
	}

	// Once a user has a concrete pin saved, an explicit disabled state must
	// survive normalization instead of being auto-enabled again.
	settings.Buttons.PowerLED.Enabled = false
	settings = NormalizeBoxSettings(settings)
	if settings.Buttons.PowerLED.Enabled {
		t.Fatal("explicitly disabled power LED must remain disabled")
	}
}

func TestButtonLEDGPIOCollisionIsRejected(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Theme:   "modern-dark",
		Audio:   AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80},
		Buttons: ButtonSettings{
			Enabled: true,
			PlayPause: GPIOButtonPin{
				Pin: 17, PullMode: "up", DebounceMS: 50,
				LED: GPIOLEDSettings{Enabled: true, Pin: 13},
			},
			Next: GPIOButtonPin{Pin: 13, PullMode: "up", DebounceMS: 50},
		},
	})
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("expected input/LED GPIO collision to be rejected")
	}
}

func TestDisabledButtonDoesNotClaimGPIOOrLED(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Theme:   "modern-dark",
		Audio:   AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80},
		Buttons: ButtonSettings{
			Enabled: true,
			PlayPause: GPIOButtonPin{
				Pin: 17, PullMode: "up", DebounceMS: 50,
				LED: GPIOLEDSettings{Enabled: true, Pin: 5},
			},
			Previous: GPIOButtonPin{
				Disabled: true, Pin: 17, PullMode: "up", DebounceMS: 50,
				LED: GPIOLEDSettings{Enabled: true, Pin: 5},
			},
		},
	})
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("disabled button/LED should not claim GPIOs: %v", err)
	}
}

func TestNavigationCollectionRoundTripsAndDefaultsOff(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nav := Navigation{Categories: []Category{{
		ID: "media", Labels: map[string]string{"de": "Medien"},
		Rows: []Row{
			{ID: "collection", Labels: map[string]string{"de": "Meine Sammlung"}, Provider: "spotify", Collection: true},
			{ID: "plain", Labels: map[string]string{"de": "Nur Metadaten"}, Provider: "spotify"},
		},
	}}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Categories) != 1 || len(got.Categories[0].Rows) != 2 {
		t.Fatalf("unexpected navigation: %#v", got)
	}
	if !got.Categories[0].Rows[0].Collection {
		t.Fatal("collection=true did not round-trip")
	}
	if got.Categories[0].Rows[1].Collection {
		t.Fatal("collection must default to false")
	}
}

func TestMigration17PreservesExistingAudibleMultiBookCollections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-before-collection.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	selection := `["BOOK1","BOOK2"]`
	if err := s.SaveNavigation(Navigation{Categories: []Category{{
		ID: "books", Labels: map[string]string{"de": "Hörbücher"},
		Rows: []Row{{
			ID: "saga", Labels: map[string]string{"de": "Meine Saga"},
			Provider: "audible", SourceType: "collection", SourceRef: selection,
		}},
	}}}); err != nil {
		s.Close()
		t.Fatal(err)
	}
	// Recreate the exact pre-v17 schema/state: the row already expresses
	// the old Audible-specific multi-book collection intent, but the generic
	// collection column does not exist yet.
	if _, err := s.db.Exec(`ALTER TABLE navigation_nodes DROP COLUMN collection`); err != nil {
		s.Close()
		t.Fatalf("drop v17 collection column: %v", err)
	}
	if _, err := s.db.Exec(`DELETE FROM schema_migrations WHERE version>=17`); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	nav, err := migrated.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if len(nav.Categories) != 1 || len(nav.Categories[0].Rows) != 1 || !nav.Categories[0].Rows[0].Collection {
		t.Fatalf("existing Audible multi-book row did not migrate to generic collection mode: %#v", nav)
	}
}

func TestSpotifyContentItemsAcceptShow(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, err := s.InsertSpotifyContentItem(SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "show", ProviderID: "show1",
		ProviderURI: "spotify:show:show1", ProviderName: "MuPi Podcast",
	})
	if err != nil {
		t.Fatalf("show insert failed: %v", err)
	}
	if item.ID != "spotify-show-show1" || item.DisplayName != "MuPi Podcast" {
		t.Fatalf("unexpected show item: %#v", item)
	}
}

func TestMigration18AddsSpotifyShowWithoutLosingExistingContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre-show.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	album, err := s.InsertSpotifyContentItem(SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "album", ProviderID: "album1",
		ProviderURI: "spotify:album:album1", ProviderName: "Album One", DisplayName: "Mein Album",
		ArtworkURL: "https://example.invalid/cover.jpg", ArtworkCachePath: "/api/artwork/cached.jpg",
	})
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	// Recreate the exact provider-type constraint used before migration 18.
	statements := []string{
		`DROP INDEX spotify_content_items_row`,
		`CREATE TABLE spotify_content_items_pre18(
		 id TEXT PRIMARY KEY,row_id TEXT NOT NULL,
		 provider_type TEXT NOT NULL CHECK(provider_type IN ('artist','album','playlist','track')),
		 provider_id TEXT NOT NULL,provider_uri TEXT NOT NULL,provider_name TEXT NOT NULL,
		 display_name TEXT NOT NULL,sort_order INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,
		 artwork_url TEXT NOT NULL DEFAULT '',artwork_cache_path TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO spotify_content_items_pre18(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path) SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path FROM spotify_content_items`,
		`DROP TABLE spotify_content_items`,
		`ALTER TABLE spotify_content_items_pre18 RENAME TO spotify_content_items`,
		`CREATE INDEX spotify_content_items_row ON spotify_content_items(row_id,sort_order)`,
		`DELETE FROM schema_migrations WHERE version >= 18`,
	}
	for _, q := range statements {
		if _, err := s.db.Exec(q); err != nil {
			s.Close()
			t.Fatalf("prepare pre-v18 schema: %v\n%s", err, q)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	got, ok, err := migrated.GetSpotifyContentItemByID(album.ID)
	if err != nil || !ok || got.DisplayName != "Mein Album" || got.ArtworkURL != album.ArtworkURL || got.ArtworkCachePath != album.ArtworkCachePath {
		t.Fatalf("existing Spotify content was not preserved: %#v ok=%v err=%v", got, ok, err)
	}
	if _, err := migrated.InsertSpotifyContentItem(SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "show", ProviderID: "show1",
		ProviderURI: "spotify:show:show1", ProviderName: "Show One",
	}); err != nil {
		t.Fatalf("migrated schema still rejects Spotify Shows: %v", err)
	}
}

// The Admin switch must affect local, Spotify, podcast and other providers
// uniformly without deleting checkpoints or needing a player restart.
func TestResumePositionsSettingHidesAndSkipsProgressWithoutDeleting(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings, err := s.EnsureBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if err != nil || settings.Player.ResumePositions != "on" {
		t.Fatalf("default checkpoint policy: %+v %v", settings.Player, err)
	}
	first := Progress{Provider: "local", MediaID: "first", PositionMS: 42000, DurationMS: 180000}
	if err := s.SaveProgress(first); err != nil {
		t.Fatal(err)
	}
	settings.Player.ResumePositions = "off"
	if err := s.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(Progress{Provider: "spotify", MediaID: "second", PositionMS: 60000}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.LoadProgress("local", "", "first"); err != nil || found {
		t.Fatalf("off must ignore an existing progress row: found=%v err=%v", found, err)
	}
	if _, _, _, found, err := s.GetProgress("local", "", "first"); err != nil || found {
		t.Fatalf("off must ignore GetProgress: found=%v err=%v", found, err)
	}
	if recent, err := s.ListRecentProgress(20); err != nil || len(recent) != 0 {
		t.Fatalf("off must hide resume list: recent=%+v err=%v", recent, err)
	}
	settings.Player.ResumePositions = "on"
	if err := s.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	persisted, found, err := s.LoadProgress("local", "", "first")
	if err != nil || !found || persisted.PositionMS != first.PositionMS {
		t.Fatalf("existing checkpoint should be restored after re-enabling: %+v found=%v err=%v", persisted, found, err)
	}
	if _, found, err := s.LoadProgress("spotify", "", "second"); err != nil || found {
		t.Fatalf("no progress must have been stored while off: found=%v err=%v", found, err)
	}
}

// TestMigration21PreservesExistingRFIDBindings checks an upgrade from the
// pre-Audible RFID constraint without losing existing cards.
func TestMigration21PreservesExistingRFIDBindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rfid-upgrade.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	original, err := s.CreateRFIDBinding("", "DEADBEEF", "spotify-album", "old-album")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	previousSchema := []string{
		`CREATE TABLE rfid_bindings_previous(
    id TEXT PRIMARY KEY,
    reader_id TEXT,
    tag_uid TEXT NOT NULL UNIQUE,
    target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station','ard-sounds-episode')),
    target_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
  )`,
		`INSERT INTO rfid_bindings_previous SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings`,
		`DROP TABLE rfid_bindings`,
		`ALTER TABLE rfid_bindings_previous RENAME TO rfid_bindings`,
		`DELETE FROM schema_migrations WHERE version>=21`,
	}
	for _, q := range previousSchema {
		if _, err := tx.Exec(q); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	kept, found, err := upgraded.GetRFIDBindingByTagUID("DEADBEEF")
	if err != nil || !found || kept.ID != original.ID || kept.TargetType != "spotify-album" || kept.TargetID != "old-album" {
		t.Fatalf("existing RFID mapping lost on migration: %#v, found=%v, err=%v", kept, found, err)
	}
	if _, err := upgraded.CreateRFIDBinding("", "ABCDEF12", "audible-book", "B012TEST42"); err != nil {
		t.Fatalf("Audible RFID mapping rejected after migration: %v", err)
	}
}

// A visible five-item Resume row must not secretly retain unlimited old
// local positions. Multiple tracks of the same album occupy only one slot.
func TestResumeHistoryLimitPrunesOldAlbumContexts(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := Navigation{Categories: []Category{{ID: "recent", Labels: map[string]string{"de": "Zuletzt gehört"}, Rows: []Row{
		{ID: "recent5", Labels: map[string]string{"de": "Fortsetzen"}, Provider: "resume-list", SourceType: "limit", SourceRef: "5"},
	}}}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		ctx := fmt.Sprintf("folder-%d", i)
		for track := 0; track < 2; track++ {
			if err = db.SaveProgress(Progress{Provider: "local", MediaID: fmt.Sprintf("song-%d-%d", i, track),
				ContextID: ctx, PositionMS: 12000, DurationMS: 180000, UpdatedAt: time.Now().Add(time.Duration(i)*time.Minute + time.Duration(track)*time.Millisecond)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	progress, err := db.ListRecentProgress(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(progress) != 10 {
		t.Fatalf("expected 5 distinct albums with two stored tracks each, got %d", len(progress))
	}
	seen := map[string]bool{}
	for _, entry := range progress {
		seen[entry.ContextID] = true
		if entry.ContextID == "folder-0" || entry.ContextID == "folder-1" || entry.ContextID == "folder-2" {
			t.Fatalf("stale album retained beyond configured history: %s", entry.ContextID)
		}
	}
	if len(seen) != 5 {
		t.Fatalf("album grouping failed: %v", seen)
	}
	if _, found, err := db.LoadProgress("local", "", "song-0-0"); err != nil || found {
		t.Fatalf("old album still resumable: found=%v err=%v", found, err)
	}
}

func TestDisplayLayoutModeRoundTrip(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"", "auto", "landscape", "portrait"} {
		settings.Display.LayoutMode = mode
		if err = ValidateBoxSettings(settings); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if err = db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		saved, ok, err := db.LoadBoxSettings()
		want := mode
		if want == "" || want == "auto" {
			want = "landscape"
		}
		if err != nil || !ok || saved.Display.LayoutMode != want {
			t.Fatalf("roundtrip %q: %v %v %q", mode, ok, err, saved.Display.LayoutMode)
		}
	}
	settings.Display.LayoutMode = "invalid"
	if ValidateBoxSettings(settings) == nil {
		t.Fatal("accepted invalid display layout")
	}
}

func TestHeadphoneVolumeLimitRangeAndPersistence(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 100}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if settings.Output.HeadphonesMaxVolume != 30 {
		t.Fatal("default changed")
	}
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-DAC.analog-stereo"
	settings.Output.TargetID = "local-headphones"
	for _, value := range []int{1, 30, 50, 51, 80, 100} {
		settings.Output.HeadphonesMaxVolume = value
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatalf("valid %d: %v", value, err)
		}
		got, _, err := db.LoadBoxSettings()
		if err != nil || got.Output.HeadphonesMaxVolume != value || EffectiveOutputMaxVolume(got) != value {
			t.Fatalf("persist %d: %v %v", value, got.Output, err)
		}
	}
	for _, value := range []int{-1, 0, 101} {
		settings.Output.HeadphonesMaxVolume = value
		if ValidateBoxSettings(settings) == nil {
			t.Fatalf("invalid %d accepted", value)
		}
	}
}

func TestCppSendspinReleaseSettings(t *testing.T) {
	s := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60, Device: "alsa/dmix:CARD=MAX98357A,DEV=0"},
		Display: DisplaySettings{Brightness: 80},
	})
	s.Services.Sendspin.Enabled = true
	s.Services.Sendspin.Engine = "cpp"
	s.Providers.MusicAssistant.Enabled = true
	s.Providers.MusicAssistant.ServerURL = "http://ma.example.test:8095"
	if err := ValidateBoxSettings(s); err != nil {
		t.Fatalf("valid local C++ selection: %v", err)
	}
	for _, target := range []string{"bluetooth:AA:BB:CC:DD:EE:FF", "ma:remote"} {
		bad := s
		bad.Output.TargetID = target
		if err := ValidateBoxSettings(bad); err == nil {
			t.Fatalf("C++ accepted nonlocal output %s", target)
		}
		bad.Services.Sendspin.Engine = "go"
		if err := ValidateBoxSettings(bad); err != nil {
			t.Fatalf("Go fallback rejected: %v", err)
		}
	}
	for _, device := range []string{"", "auto", "pipewire/mupibox_audio_bus", "invalid-CARD=x"} {
		bad := s
		bad.Audio.Device = device
		if err := ValidateBoxSettings(bad); err == nil {
			t.Fatalf("C++ accepted implicit output %q", device)
		}
	}
	for _, url := range []string{"http://ma.example.test/proxy", "http://demo-user:demo-password@ma.example.test", "http://ma.example.test/?token=example"} {
		bad := s
		bad.Providers.MusicAssistant.ServerURL = url
		if err := ValidateBoxSettings(bad); err == nil {
			t.Fatal("C++ accepted indirect or credential-bearing URL")
		}
	}
}
