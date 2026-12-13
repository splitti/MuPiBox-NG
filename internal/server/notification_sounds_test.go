package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestNotificationSoundPresetsAndAssets(t *testing.T) {
	if len(notificationTemplates) < 6 {
		t.Fatalf("expected original sound plus five presets, got %d", len(notificationTemplates))
	}
	seen := make(map[string]bool)
	for _, preset := range notificationTemplates {
		if seen[preset.ID] {
			t.Fatalf("duplicate notification preset: %s", preset.ID)
		}
		seen[preset.ID] = true
		if preset.File == "" {
			t.Fatalf("preset %s has no file", preset.ID)
		}
		path, err := notificationSoundPath(preset.ID)
		if err != nil {
			t.Fatalf("%s not resolvable: %v", preset.ID, err)
		}
		bytes, err := os.ReadFile(path)
		if err != nil || len(bytes) < 44 {
			t.Fatalf("%s: missing/empty asset: %v", preset.ID, err)
		}
		if strings.HasSuffix(filepath.Ext(path), ".wav") {
			if string(bytes[:4]) != "RIFF" || string(bytes[8:12]) != "WAVE" {
				t.Fatalf("%s is not WAV", preset.ID)
			}
		}
	}
	for _, id := range []string{"../etc/shadow", "startup_soft_retro", "../../oops", "notification_missing"} {
		if _, err := notificationSoundPath(id); err == nil {
			t.Errorf("disallowed notification sound ID %q", id)
		}
	}
}

func TestNotificationSoundDefaultsToOriginalPop(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{})
	if settings.Audio.NotificationSoundID != defaultNotificationSoundID {
		t.Fatalf("original pop must remain default, got %q", settings.Audio.NotificationSoundID)
	}
	settings.Audio.NotificationSoundID = "notification_soft_chime"
	normalized := store.NormalizeBoxSettings(settings)
	if normalized.Audio.NotificationSoundID != "notification_soft_chime" {
		t.Fatalf("selected preset lost after normalization: %q", normalized.Audio.NotificationSoundID)
	}
}
