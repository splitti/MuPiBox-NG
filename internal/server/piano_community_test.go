package server

import (
	"archive/zip"
	"bytes"
	"mupibox/internal/store"
	"testing"
)

func TestCommunityPianoReplacesLegacyLauncherOnlyWhenActive(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Services: store.ServiceSettings{Piano: store.PianoServiceSettings{Enabled: true}, CommunityApps: &store.CommunityAppsServiceSettings{Enabled: true}}})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	row := HomeRowConfig{ID: "piano"}
	if len(api.pianoItemsForRow(row)) != 1 {
		t.Fatal("legacy piano missing before installation")
	}
	var blob bytes.Buffer
	z := zip.NewWriter(&blob)
	for name, body := range map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.mupi-klavier","name":"MuPi Klavier","version":"0.1.0","runtime":"web","entry":"index.html","category":"learning","permissions":[]}`,
		"index.html":    "<!doctype html><title>Klavier</title>",
	} {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(body)); e != nil {
			t.Fatal(e)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	manager := pluginAppManager()
	if _, err = manager.Install(blob.Bytes(), []string{}); err != nil {
		t.Fatal(err)
	}
	if len(api.pianoItemsForRow(row)) != 0 {
		t.Fatal("duplicate piano launcher after installation")
	}
	if err = manager.SetEnabled("community.mupi-klavier", false); err != nil {
		t.Fatal(err)
	}
	if len(api.pianoItemsForRow(row)) != 1 {
		t.Fatal("legacy fallback missing after disabling replacement")
	}
	if err = manager.SetEnabled("community.mupi-klavier", true); err != nil {
		t.Fatal(err)
	}
	cfg.Services.CommunityApps.Enabled = false
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if len(api.pianoItemsForRow(row)) != 1 {
		t.Fatal("legacy fallback missing when community apps disabled")
	}
}
