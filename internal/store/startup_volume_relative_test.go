package store

import (
	"path/filepath"
	"testing"
)

func TestRelativeStartupVolumeMatchesUserFacingVolume(t *testing.T) {
	cases := []struct{ max, percent, want int }{
		{50, 50, 25}, {50, 100, 50}, {60, 50, 30}, {60, 20, 12},
		{100, 50, 50}, {35, 50, 18}, {50, 0, 0}, {1, 50, 1},
	}
	for _, tc := range cases {
		if got := RelativeStartupVolume(tc.percent, tc.max); got != tc.want {
			t.Errorf("max=%d ui=%d: raw=%d, want %d", tc.max, tc.percent, got, tc.want)
		}
	}
}

func TestOldAbsoluteStartupVolumeNeverChangesOnRead(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "startup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "en",
		Audio: AudioSettings{StartupVolume: 25, MaxVolume: 50}, Theme: "modern-dark",
		Display: DisplaySettings{Brightness: 80}})
	if err := db.SaveBoxSettings(legacy); err != nil {
		t.Fatal(err)
	}
	saved, found, err := db.LoadBoxSettings()
	if err != nil || !found {
		t.Fatalf("read old settings: %v found %t", err, found)
	}
	if saved.Audio.StartupVolume != 25 || saved.Audio.StartupVolumeRelative ||
		StartupVolumeDisplayPercent(saved.Audio) != 50 {
		t.Fatalf("existing level altered on upgrade: %#v", saved.Audio)
	}
}

func TestRelativeStartupVolumePreservesDisplayPercentAcrossMaxChange(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "relative.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	v := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de",
		Audio: AudioSettings{StartupVolumeRelative: true, StartupVolumePercent: 50, MaxVolume: 50},
		Theme: "modern-dark", Display: DisplaySettings{Brightness: 80}})
	if v.Audio.StartupVolume != 25 {
		t.Fatalf("effective volume=%d, want 25", v.Audio.StartupVolume)
	}
	if err := db.SaveBoxSettings(v); err != nil {
		t.Fatal(err)
	}
	stored, found, err := db.LoadBoxSettings()
	if err != nil || !found {
		t.Fatalf("load: %v, found=%t", err, found)
	}
	if stored.Audio.StartupVolume != 25 || StartupVolumeDisplayPercent(stored.Audio) != 50 {
		t.Fatalf("bad stored startup: %#v", stored.Audio)
	}
	stored.Audio.MaxVolume = 40
	if err := db.SaveBoxSettings(stored); err != nil {
		t.Fatal(err)
	}
	stored, _, err = db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if stored.Audio.StartupVolume != 20 || stored.Audio.StartupVolumePercent != 50 {
		t.Fatalf("relative startup moved after lowering max: %#v", stored.Audio)
	}
}

func TestRelativeStartupVolumeRejectsInvalidPercent(t *testing.T) {
	v := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de",
		Audio: AudioSettings{StartupVolumeRelative: true, StartupVolumePercent: 101, StartupVolume: 20, MaxVolume: 50},
		Theme: "modern-dark", Display: DisplaySettings{Brightness: 80}})
	if err := ValidateBoxSettings(v); err == nil {
		t.Fatal("invalid relative percent accepted")
	}
}
