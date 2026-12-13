package store

import "testing"

func validPhase14PlayerSettings() BoxSettings {
	return NormalizeBoxSettings(BoxSettings{
		Language:      "de",
		AdminLanguage: "en",
		Audio: AudioSettings{
			StartupVolume: 30,
			MaxVolume:     60,
		},
		Display: DisplaySettings{
			Brightness: 100,
		},
		Theme: "modern-dark",
	})
}

func TestPlayerSettingsDefaultToDedicated(t *testing.T) {
	settings := validPhase14PlayerSettings()
	if settings.Player.Mode != "dedicated" {
		t.Fatalf("player mode=%q want dedicated", settings.Player.Mode)
	}
	if settings.Player.SeekStepSeconds != 10 {
		t.Fatalf("seek step=%d want 10", settings.Player.SeekStepSeconds)
	}
	if settings.Player.SeekButtons != "on" {
		t.Fatalf("seek buttons=%q want on for backward-compatible default", settings.Player.SeekButtons)
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("default player settings must validate: %v", err)
	}
}

func TestPlayerSettingsAllowPersistent(t *testing.T) {
	settings := validPhase14PlayerSettings()
	settings.Player.Mode = "persistent"
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("persistent player mode must validate: %v", err)
	}
}

func TestPlayerSettingsAllowHiddenSeekButtons(t *testing.T) {
	settings := validPhase14PlayerSettings()
	settings.Player.SeekButtons = "off"
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("hidden seek buttons must validate: %v", err)
	}
}

func TestPlayerSettingsRejectUnknownSeekButtonMode(t *testing.T) {
	settings := validPhase14PlayerSettings()
	settings.Player.SeekButtons = "sometimes"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("unknown seek-button mode must be rejected")
	}
}

func TestPlayerSettingsRejectUnknownMode(t *testing.T) {
	settings := validPhase14PlayerSettings()
	settings.Player.Mode = "floating"
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("unknown player mode must be rejected")
	}
}

func TestMiniPlayerSizeBackwardsCompatibleAndValidated(t *testing.T) {
	base := validPhase14PlayerSettings()
	if base.Player.MiniPlayerSize != "standard" {
		t.Fatalf("legacy default=%q", base.Player.MiniPlayerSize)
	}
	for _, size := range []string{"slim", "standard", "compact"} {
		value := base
		value.Player.MiniPlayerSize = size
		value.Player.Mode = "persistent"
		if err := ValidateBoxSettings(value); err != nil {
			t.Errorf("%s rejected: %v", size, err)
		}
	}
	base.Player.MiniPlayerSize = "large"
	if got := NormalizeBoxSettings(base).Player.MiniPlayerSize; got != "standard" {
		t.Errorf("retired large layout should migrate to standard, got %q", got)
	}
	base.Player.MiniPlayerSize = "gigantic"
	if err := ValidateBoxSettings(base); err == nil {
		t.Error("unexpected unknown miniplayer size accepted")
	}
}

func TestGalleryNASFolderValidation(t *testing.T) {
	base := validPhase14PlayerSettings()
	if base.Services.Gallery.NASFolder != "Fotos" {
		t.Fatalf("gallery NAS default=%q", base.Services.Gallery.NASFolder)
	}
	for _, folder := range []string{"Fotos", "Fotos/Familie", "Pictures/Photo albums"} {
		v := base
		v.Services.Gallery.NASFolder = folder
		if err := ValidateBoxSettings(v); err != nil {
			t.Errorf("%q unexpectedly rejected: %v", folder, err)
		}
	}
	for _, folder := range []string{"/etc", "../secret", "Fotos/../secret", "Fotos//secret", "Fotos/./private", ".", ""} {
		v := base
		v.Services.Gallery.NASFolder = folder
		if err := ValidateBoxSettings(v); err == nil {
			t.Errorf("%q unexpectedly accepted", folder)
		}
	}
}

func TestGalleryFadeSettingsAndShuffleModes(t *testing.T) {
	base := validPhase14PlayerSettings()
	for _, fade := range []int{0, 1, 2, 10, 25, 49, 50} {
		for _, shuffle := range []string{"off", "album", "all"} {
			sample := base
			sample.Services.Gallery.SlideshowFadeTenths = fade
			sample.Services.Gallery.SlideshowShuffle = shuffle
			sample.Services.Gallery.SlideshowIncludeSubdirs = true
			if err := ValidateBoxSettings(sample); err != nil {
				t.Errorf("valid gallery fade=%d shuffle=%s rejected: %v", fade, shuffle, err)
			}
		}
	}
	for _, invalid := range []int{-1, 51, 100} {
		sample := base
		sample.Services.Gallery.SlideshowFadeTenths = invalid
		if err := ValidateBoxSettings(sample); err == nil {
			t.Errorf("invalid fade %d accepted", invalid)
		}
	}
	sample := base
	sample.Services.Gallery.SlideshowShuffle = "shuffle_forever"
	if err := ValidateBoxSettings(sample); err == nil {
		t.Fatal("unknown shuffle mode allowed")
	}
}

func TestGalleryFadeZeroMeansNoTransitionWhileUnsetKeepsLegacyFade(t *testing.T) {
	base := validPhase14PlayerSettings()
	if !base.Services.Gallery.SlideshowFadeConfigured || base.Services.Gallery.SlideshowFadeTenths != 2 {
		t.Fatalf("old boxes should retain short 0.2s crossfade: %+v", base.Services.Gallery)
	}
	base.Services.Gallery.SlideshowFadeTenths = 0
	normalized := NormalizeBoxSettings(base)
	if !normalized.Services.Gallery.SlideshowFadeConfigured || normalized.Services.Gallery.SlideshowFadeTenths != 0 {
		t.Fatal("explicit 0 must remain a valid immediate cut after settings normalization")
	}
	if err := ValidateBoxSettings(normalized); err != nil {
		t.Fatal(err)
	}
}
