package store

import (
	"encoding/json"
	"testing"
)

func TestUpdateAdminLanguageDoesNotValidateOrRewriteUnrelatedSettings(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := validPhase14PlayerSettings()
	settings.AdminLanguage = "en"
	settings.AdminLanguageAutoDetect = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	// Simulate settings saved by an older version, plus an unrecognized field.
	_, err = db.db.Exec(`UPDATE settings SET value=json_set(value,
		'$.display.screensaver_style', 'legacy-style',
		'$.future_field', json('{"keep":true}'))
		WHERE key='box.settings'`)
	if err != nil {
		t.Fatal(err)
	}
	db.invalidateBoxSettingsCache()
	before, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("legacy settings: ok=%v err=%v", ok, err)
	}
	if err := db.SaveBoxSettings(before); err == nil {
		t.Fatal("test setup should fail the regular full-settings validator")
	}

	updated, err := db.UpdateAdminLanguage("DE")
	if err != nil || !updated {
		t.Fatalf("language-only save: updated=%v err=%v", updated, err)
	}
	got, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("reloading after language save: ok=%v err=%v", ok, err)
	}
	if got.AdminLanguage != "de" || got.AdminLanguageAutoDetect {
		t.Fatalf("admin language or autodetect not updated: %#v", got)
	}
	if got.Display.ScreensaverStyle != "legacy-style" {
		t.Fatalf("unrelated display setting changed: %q", got.Display.ScreensaverStyle)
	}

	var raw string
	if err := db.db.QueryRow(`SELECT value FROM settings WHERE key='box.settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		t.Fatal(err)
	}
	future, ok := saved["future_field"].(map[string]any)
	if !ok || future["keep"] != true {
		t.Fatalf("unknown persisted field lost: %v", saved["future_field"])
	}
}

func TestUpdateAdminLanguageRejectsInvalidLanguageWithoutChangingSettings(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if updated, err := db.UpdateAdminLanguage("xx"); err == nil || updated {
		t.Fatalf("invalid language accepted: updated=%v err=%v", updated, err)
	}
	if updated, err := db.UpdateAdminLanguage("de"); err != nil || updated {
		t.Fatalf("missing settings row: updated=%v err=%v", updated, err)
	}
}
