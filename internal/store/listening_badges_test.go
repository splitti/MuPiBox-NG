package store

import "testing"

func TestListeningBadgeToggleOptInPersistenceAndHistory(t *testing.T) {
	base := BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}}
	cfg := NormalizeBoxSettings(base)
	if cfg.Player.ListeningBadges != "off" {
		t.Fatalf("legacy setting must default off, got %q", cfg.Player.ListeningBadges)
	}
	if err := ValidateBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveProgress(Progress{Provider: "local", MediaID: "chapter", ContextID: "book", PositionMS: 100000, DurationMS: 100000, Completed: true}); err != nil {
		t.Fatal(err)
	}
	cfg.Player.ListeningBadges = "on"
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	saved, exists, err := db.LoadBoxSettings()
	if err != nil || !exists || saved.Player.ListeningBadges != "on" {
		t.Fatalf("badge switch wasn't persisted: %+v %v", saved.Player, err)
	}
	saved.Player.ListeningBadges = "off"
	if err := db.SaveBoxSettings(saved); err != nil {
		t.Fatal(err)
	}
	history, err := db.ListListeningHistory()
	if err != nil || len(history) != 1 || !history[0].Completed {
		t.Fatalf("disabling the indicator must not erase history: %+v, %v", history, err)
	}
	saved.Player.ListeningBadges = "invalid"
	if err := ValidateBoxSettings(saved); err == nil {
		t.Fatal("invalid listening badges mode accepted")
	}
}
