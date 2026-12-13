package main

import (
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func migrationSettings() store.BoxSettings {
	return store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "en",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100},
		Theme:   "modern-dark",
		Update:  store.UpdateSettings{Channel: "development", ManifestSource: officialReleaseManifest},
	})
}

func TestLegacyDevelopmentChannelMigratesToAutoOnce(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := migrationSettings()
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	got, err := migratePromotedUpdateChannel(db, settings, "0.1.0-test.4")
	if err != nil {
		t.Fatal(err)
	}
	if got.Update.Channel != "auto" || !got.Update.AutoPromotionMigrated {
		t.Fatalf("migration got %#v", got.Update)
	}
	reloaded, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("reload err=%v ok=%v", err, ok)
	}
	if reloaded.Update.Channel != "auto" || !reloaded.Update.AutoPromotionMigrated {
		t.Fatalf("persisted migration got %#v", reloaded.Update)
	}
}

func TestPromotedReleaseDoesNotOverrideLaterExplicitDevelopmentChoice(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := migrationSettings()
	settings.Update.AutoPromotionMigrated = true
	got, err := migratePromotedUpdateChannel(db, settings, "0.1.0-test.4")
	if err != nil {
		t.Fatal(err)
	}
	if got.Update.Channel != "development" {
		t.Fatalf("explicit Development choice was overwritten: %#v", got.Update)
	}
}

func TestDevelopmentBridgeConsumesLegacyPromotionMigration(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := migrationSettings()
	got, err := migratePromotedUpdateChannel(db, settings, "0.1.1-dev.1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Update.Channel != "auto" || !got.Update.AutoPromotionMigrated {
		t.Fatalf("Development bridge must migrate the legacy default to Auto: %#v", got.Update)
	}
}
