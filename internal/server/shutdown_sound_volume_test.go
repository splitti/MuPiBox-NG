package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestShutdownSoundIsNoLouderThanTheStartupVolume(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 25, MaxVolume: 80}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api := &API{Store: db, Player: player}
	for _, tc := range []struct{ current, want int }{
		{80, 25}, // listened at the maximum: capped at the startup volume
		{25, 25},
		{10, 10}, // a quieter box stays quiet
	} {
		if err := player.Execute(core.Command{Action: "volume", Value: float64(tc.current)}); err != nil {
			t.Fatal(err)
		}
		if got := api.shutdownSoundVolume(); got != tc.want {
			t.Fatalf("box volume %d: shutdown sound at %d, want %d", tc.current, got, tc.want)
		}
		if got := api.currentBoxVolume(); got != tc.current {
			t.Fatalf("other system sounds must keep the box volume %d, got %d", tc.current, got)
		}
	}
	settings.Audio.StartupVolume = 0
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.shutdownSoundVolume(); got != 10 {
		t.Fatalf("a box that starts muted keeps the box volume for the shutdown sound, got %d", got)
	}
}

func TestShutdownSoundPlaysAtTheCappedVolume(t *testing.T) {
	api := phase23DisabledSoundAPI(t)
	oldDir := systemSoundDir
	systemSoundDir = t.TempDir()
	t.Cleanup(func() { systemSoundDir = oldDir })
	if err := os.WriteFile(filepath.Join(systemSoundDir, defaultShutdownSoundID+".wav"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	argsFile := filepath.Join(bin, "args")
	if err := os.WriteFile(filepath.Join(bin, "mpv"), []byte("#!/usr/bin/env bash\necho \"$@\" > "+argsFile+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Audio.ShutdownSoundEnabled = true
	settings.Audio.StartupVolume = 30
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api.Player = player
	if err := player.Execute(core.Command{Action: "volume", Value: 60}); err != nil {
		t.Fatal(err)
	}
	if err := api.PlayShutdownSoundOnceBlocking(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "--volume=30") {
		t.Fatalf("shutdown sound at the maximum box volume: %s", raw)
	}
}
