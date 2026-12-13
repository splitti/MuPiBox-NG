package server

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestAdminLanguageEndpointIgnoresLegacyScreensaverSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-settings.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defaults := store.BoxSettings{
		Language:                "de",
		AdminLanguage:           "en",
		AdminLanguageAutoDetect: true,
		TTS:                     store.TTSSettings{Language: "de"},
		Audio:                   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:                 store.DisplaySettings{Brightness: 100},
		Theme:                   "modern-dark",
	}
	if _, err := db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate a pre-existing, no longer valid screensaver style.
	conn, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(`UPDATE settings SET value=json_set(value, '$.display.screensaver_style', 'legacy-style') WHERE key='box.settings'`)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := (&API{Store: db}).Handler()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings/admin-language", strings.NewReader(`{"admin_language":"de"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"admin_language":"de"`) {
		t.Fatalf("language update blocked by legacy settings: status=%d body=%s", w.Code, w.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || settings.AdminLanguage != "de" || settings.AdminLanguageAutoDetect ||
		settings.Display.ScreensaverStyle != "legacy-style" {
		t.Fatalf("settings after update: %#v ok=%v err=%v", settings, ok, err)
	}
}
