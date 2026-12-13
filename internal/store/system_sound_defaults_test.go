package store

import "testing"

func TestSystemSoundDefaultsOnlyEnableStartup(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de",
		Audio:    AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Theme:    "modern-dark",
	})
	if !settings.Audio.SystemSoundsConfigured {
		t.Fatal("system sound defaults were not marked configured")
	}
	if !settings.Audio.StartSoundEnabled {
		t.Fatal("startup sound should be enabled by default")
	}
	if settings.Audio.ShutdownSoundEnabled {
		t.Fatal("shutdown sound should be disabled by default")
	}
	if settings.Audio.ShutdownSoundID != "shutdown_mupibox_chime" {
		t.Fatalf("shutdown default=%q", settings.Audio.ShutdownSoundID)
	}
	if settings.Audio.ButtonSoundEnabled {
		t.Fatal("button sound should be disabled by default")
	}
	if settings.Audio.StartSoundID != "startup_soft_retro" {
		t.Fatalf("startup default=%q", settings.Audio.StartSoundID)
	}
	if settings.MuPiHAT.BatteryWarningEnabled {
		t.Fatal("battery warning sound should be disabled by default")
	}
	if settings.MuPiHAT.BatteryWarningSoundID != "battery_low_oyster" {
		t.Fatalf("battery warning default=%q", settings.MuPiHAT.BatteryWarningSoundID)
	}
	if !settings.MuPiHAT.BatteryAutoShutdownEnabled {
		t.Fatal("battery protective shutdown should remain enabled by default")
	}
}
