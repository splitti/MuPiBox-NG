package store

import "testing"

func inputLimitSettings(limit int) BoxSettings {
	return BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80},
		MuPiHAT: MuPiHATSettings{Enabled: true, CurrentLimitMA: limit},
	}
}

func TestMuPiHATInputCurrentLimitAcceptsOnlyTheThreeProfiles(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(inputLimitSettings(1790)); err != nil {
		t.Fatal(err)
	}
	for _, valid := range []int{1790, 2200, 2700} {
		settings, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.MuPiHAT.CurrentLimitMA = valid
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatalf("%d mA must be valid: %v", valid, err)
		}
		stored, _, _ := db.LoadBoxSettings()
		if stored.MuPiHAT.CurrentLimitMA != valid {
			t.Fatalf("stored %d, want %d", stored.MuPiHAT.CurrentLimitMA, valid)
		}
	}
	for _, invalid := range []int{-1, 100, 1000, 1789, 2100, 2240, 3000, 3300, 5000} {
		settings, _, _ := db.LoadBoxSettings()
		settings.MuPiHAT.CurrentLimitMA = invalid
		if err := db.SaveBoxSettings(settings); err == nil {
			t.Fatalf("%d mA must be rejected", invalid)
		}
	}
}

func TestMuPiHATInputCurrentLimitDefaultsToSafeWhenMissing(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// An old configuration (or a fresh one) without the field: value 0 on disk.
	if _, err := db.EnsureBoxSettings(inputLimitSettings(0)); err != nil {
		t.Fatal(err)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.MuPiHAT.CurrentLimitMA != 1790 {
		t.Fatalf("missing limit must default to Safe 1790 mA, got %d", settings.MuPiHAT.CurrentLimitMA)
	}
}
