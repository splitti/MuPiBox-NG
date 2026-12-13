package server

import (
	"path/filepath"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestCurrentBoxVolumeUsesControllerAndAllowsMute(t *testing.T) {
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 65, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	a := &API{Player: player}
	if got := a.currentBoxVolume(); got != 42 {
		t.Fatalf("volume=%d want 42", got)
	}
	if err := player.Execute(core.Command{Action: "volume", Value: 0}); err != nil {
		t.Fatal(err)
	}
	if got := a.currentBoxVolume(); got != 0 {
		t.Fatalf("muted volume=%d want 0", got)
	}
}

func TestCurrentBoxVolumeFallsBackToPersistedStartupVolume(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "en", Theme: "modern-dark",
		Audio:   store.AudioSettings{StartupVolume: 33, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
	})
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	if got := a.currentBoxVolume(); got != 33 {
		t.Fatalf("volume=%d want 33", got)
	}
}
