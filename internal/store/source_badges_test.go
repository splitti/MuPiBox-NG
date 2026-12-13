package store

import "testing"

func TestSourceBadgesDefaultsValidationAndPersistence(t *testing.T) {
	base := BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	cfg := NormalizeBoxSettings(base)
	if cfg.Player.SourceBadges != "off" {
		t.Fatalf("legacy configuration should default off, got %q", cfg.Player.SourceBadges)
	}
	if err := ValidateBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Player.SourceBadges = "on"
	if err := ValidateBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || saved.Player.SourceBadges != "on" {
		t.Fatalf("source badge setting lost: %v, %#v", err, saved.Player)
	}
	saved.Player.SourceBadges = "invalid"
	if err := ValidateBoxSettings(saved); err == nil {
		t.Fatal("invalid source_badges option accepted")
	}
}
