package store

import "testing"

func TestTIDALExperimentalSettingsAreOffByDefaultAndRequireConsent(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   AudioSettings{MaxVolume: 70, StartupVolume: 25},
		Display: DisplaySettings{Brightness: 80},
	})
	if settings.Providers.TIDAL.Enabled || settings.Providers.TIDAL.Acknowledged {
		t.Fatal("experimental provider must be off by default")
	}
	settings.Providers.TIDAL.Enabled = true
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("experimental TIDAL cannot be enabled without acknowledgement")
	}
	settings.Providers.TIDAL.Acknowledged = true
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("acknowledged experimental TIDAL setting rejected: %v", err)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || !loaded.Providers.TIDAL.Enabled || !loaded.Providers.TIDAL.Acknowledged {
		t.Fatalf("TIDAL opt-in was not persisted: %#v, %v", loaded.Providers.TIDAL, err)
	}
	loaded.Providers.TIDAL.Enabled = false
	if err := db.SaveBoxSettings(loaded); err != nil {
		t.Fatal(err)
	}
	again, _, err := db.LoadBoxSettings()
	if err != nil || again.Providers.TIDAL.Enabled {
		t.Fatal("TIDAL off switch did not persist")
	}
}
