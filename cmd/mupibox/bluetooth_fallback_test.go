package main

import (
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func TestPreferredBluetoothOutputSurvivesTemporaryLocalFallback(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	defaults := store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio: store.AudioSettings{
			Device: "alsa/dmix:CARD=MAX98357A,DEV=0", StartupVolume: 25, MaxVolume: 50,
		},
		Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark",
	}
	settings, err := db.EnsureBoxSettings(defaults)
	if err != nil {
		t.Fatal(err)
	}
	settings.Output.TargetID = "bluetooth:02:99:00:00:00:0D"
	settings.Bluetooth.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	// A transient local fallback preserves the user's preferred Bluetooth
	// output; the monitor can reconnect this device automatically later.
	preferred, err := preferredBluetoothOutput(db, "11:22:33:44:55:66")
	if err != nil || preferred {
		t.Fatalf("unrelated Bluetooth output: preferred=%v err=%v", preferred, err)
	}
	preferred, err = preferredBluetoothOutput(db, "02:99:00:00:00:0d")
	if err != nil || !preferred {
		t.Fatalf("selected Bluetooth output: preferred=%v err=%v", preferred, err)
	}
	got, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Output.TargetID != "bluetooth:02:99:00:00:00:0D" ||
		got.Audio.Device != defaults.Audio.Device ||
		got.Audio.StartupVolume != 25 || got.Audio.MaxVolume != 50 ||
		!got.Bluetooth.Enabled {
		t.Fatalf("local fallback modified other settings: %#v", got)
	}
	// An explicit manual local selection cancels future automatic connects.
	got.Output.TargetID = "local"
	if err := db.SaveBoxSettings(got); err != nil {
		t.Fatal(err)
	}
	preferred, err = preferredBluetoothOutput(db, "02:99:00:00:00:0d")
	if err != nil || preferred {
		t.Fatalf("explicit local output should cancel Bluetooth preference: preferred=%v err=%v", preferred, err)
	}
}
