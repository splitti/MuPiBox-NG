package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

// A saved cover/progress entry is not evidence of a playable provider:
// readiness requires a successful remote Audible library check.
func TestAudibleReadinessOnlyAfterSuccessfulSync(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	cfg.Providers.Audible.Enabled = true
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper.py")
	python := filepath.Join(dir, "fake-python")
	for _, name := range []string{"auth.json", "auth.key"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(helper, []byte("# helper fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeScript := func(result string) {
		t.Helper()
		script := "#!/bin/sh\nprintf '%s\\n' '" + result + "'\n"
		if err := os.WriteFile(python, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{
		Store:             db,
		AudiblePythonPath: python,
		AudibleHelperPath: helper,
		AudibleStateDir:   dir,
		System:            func() SystemStatus { return SystemStatus{Online: true} },
	}
	api.internet.Store(internetOnline)
	if api.currentSystemStatus().AudibleReady {
		t.Fatal("Audible must not be ready merely because auth files exist")
	}
	writeScript(`{"connected":true,"items":[]}`)
	if _, err := api.syncAudibleProgress(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !api.currentSystemStatus().AudibleReady {
		t.Fatal("successful library sync must unlock Audible")
	}
	api.internet.Store(internetOffline)
	if api.currentSystemStatus().AudibleReady {
		t.Fatal("offline Audible must not be ready")
	}
	api.internet.Store(internetOnline)
	writeScript(`{"connected":false,"items":[]}`)
	if _, err := api.syncAudibleProgress(context.Background()); err == nil {
		t.Fatal("missing Audible session must fail the sync")
	}
	if api.currentSystemStatus().AudibleReady {
		t.Fatal("failed sync must relock Audible")
	}
	writeScript(`{"connected":true,"items":[]}`)
	if _, err := api.syncAudibleProgress(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "auth.key")); err != nil {
		t.Fatal(err)
	}
	if api.currentSystemStatus().AudibleReady {
		t.Fatal("missing auth must relock Audible")
	}
}
