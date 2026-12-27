package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func versionedPackage(t *testing.T, version string, permissions []string) []byte {
	t.Helper()
	manifest, err := json.Marshal(pluginapps.Manifest{APIVersion: "1", ID: "community.timerfixture", Name: "Timer", Version: version, Runtime: "web", Entry: "index.html", Permissions: permissions})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range map[string]string{"manifest.json": string(manifest), "index.html": "<!doctype html>"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpdateKeepsTimersUntilTheyAreNoLongerAllowed(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "en", AdminLanguage: "en", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}})
	settings.ParentalControl.CameraApprovedApps = []string{"community.timerfixture"}
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	if err := api.pluginTimers.initialize(db); err != nil {
		t.Fatal(err)
	}
	const id = "community.timerfixture"
	put := func(version string, permissions ...string) error {
		_, err := api.installPluginApp(manager, id, func() (pluginapps.App, error) {
			return manager.Install(versionedPackage(t, version, permissions), permissions)
		})
		return err
	}
	if err := put("1.0.0", "timers"); err != nil {
		t.Fatal(err)
	}
	if current, _ := api.currentSettings(); len(current.ParentalControl.CameraApprovedApps) != 0 {
		t.Fatal("new code kept the camera approval")
	}
	if err := api.pluginTimers.set(pluginTimerKey{AppID: id, Slot: 1}, "1.0.0", time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	count := func(version string) int { return len(api.pluginTimers.list(id, "", version)) }

	broken := errors.New("broken package")
	if _, err := api.installPluginApp(manager, id, func() (pluginapps.App, error) { return pluginapps.App{}, broken }); !errors.Is(err, broken) || pluginInstallStatus(err) != 400 {
		t.Fatal(err)
	}
	if count("1.0.0") != 1 {
		t.Fatal("a failed update deleted the timer")
	}
	if err := put("1.1.0", "timers", "storage"); err != nil || count("1.1.0") != 1 {
		t.Fatalf("timer lost by the update: %v", err)
	}
	// Also after a restart of the core.
	var restarted pluginTimerState
	if err := restarted.initialize(db); err != nil || len(restarted.list(id, "", "1.1.0")) != 1 {
		t.Fatalf("not saved: %v", err)
	}
	if err := put("1.2.0", "storage"); err != nil || count("1.1.0")+count("1.2.0") != 0 {
		t.Fatalf("timer kept without permission: %v", err)
	}
}
