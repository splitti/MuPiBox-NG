package pluginapps

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunnerSceneContract(t *testing.T) {
	const scene = `{"sceneVersion":1,"background":"#123456","elements":[],"engine":"mupi-run-v1"}`
	perms := []string{"audio", "controller", "storage"}
	assets := map[string]bool{}
	for name := range runnerArt {
		assets[name] = true
	}
	for _, name := range []string{"music.wav", "jump.wav", "slide.wav", "collect.wav"} {
		assets["assets/audio/"+name] = true
	}
	if err := ValidateQtScene([]byte(scene), assets, perms); err != nil {
		t.Fatal(err)
	}
	if err := ValidateQtScene([]byte(scene), assets, perms[:2]); err == nil {
		t.Fatal("runner accepted without storage")
	}
	if err := ValidateQtScene([]byte(strings.Replace(scene, "mupi-run-v1", "external.qml", 1)), assets, perms); err == nil {
		t.Fatal("unknown engine accepted")
	}
	notice := strings.Replace(scene, `"elements":[]`, `"elements":[{"type":"button","x":30,"y":30,"width":100,"height":50,"action":"exit","text":"Back"}]`, 1)
	if err := ValidateQtScene([]byte(notice), assets, perms); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(notice, `"exit"`, `"saveScore"`, 1),
		strings.Replace(notice, `"width":100`, `"width":900`, 1),
	} {
		if err := ValidateQtScene([]byte(invalid), assets, perms); err == nil {
			t.Fatal("accepted invalid fallback")
		}
	}
	extras := strings.Replace(scene, `"engine":`, `"optionalSounds":["run"],"engine":`, 1)
	if err := ValidateQtScene([]byte(extras), assets, perms); err == nil {
		t.Fatal("accepted missing optional sample")
	}
	assets["assets/audio/run.wav"] = true
	if err := ValidateQtScene([]byte(extras), assets, perms); err != nil {
		t.Fatal(err)
	}
	for _, names := range []string{`["run","run"]`, `["new-name"]`} {
		if err := ValidateQtScene([]byte(strings.Replace(extras, `["run"]`, names, 1)), assets, perms); err == nil {
			t.Fatal("accepted invalid optional sounds", names)
		}
	}
	delete(assets, "assets/ground-atlas.png")
	if err := ValidateQtScene([]byte(scene), assets, perms); err == nil {
		t.Fatal("runner accepted incomplete art")
	}
}

func TestRunnerPreviewIDRejectsWebReplacement(t *testing.T) {
	web := validSample()
	web.ID = "community.mupi-run-native"
	if _, err := Inspect(sampleArchive(t, web, nil)); err == nil {
		t.Fatal("reserved preview ID accepted a Web package")
	}
}

// Exercise the published media bundle through the same manager used by the catalog.
func TestRunnerPackagedLifecycle(t *testing.T) {
	path := os.Getenv("MUPI_RUN_PREVIEW_PACKAGE")
	if path == "" {
		t.Skip("set MUPI_RUN_PREVIEW_PACKAGE to the built data package")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Root: t.TempDir()}
	manifest, err := Inspect(data)
	if err != nil || manifest.ID != "community.mupi-run-native" {
		t.Fatalf("inspect: %v %v", manifest, err)
	}
	id := manifest.ID
	if _, err = m.Install(data, manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	if err = m.StorageSet(id, "bestMeters", json.RawMessage("1234")); err != nil {
		t.Fatal(err)
	}
	if err = m.SetEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	if _, err = m.File(id, "assets/title.png"); err == nil {
		t.Fatal("disabled preview served assets")
	}
	if _, err = m.Install(data, manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	app, err := m.Lookup(id)
	if err != nil || app.Enabled || app.Version != manifest.Version {
		t.Fatalf("unexpected update state: %+v %v", app, err)
	}
	if err = m.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if v, err := m.StorageGet(id, "bestMeters"); err != nil || string(v) != "1234" {
		t.Fatalf("lost record %s: %v", v, err)
	}
	if err = m.Remove(id); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Lookup(id); err == nil {
		t.Fatal("removed preview listed")
	}

	// Copy other compressed members verbatim to exercise archive-level validation.
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"assets/title.png", "manifest.json"} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			out := zip.NewWriter(&buf)
			for _, file := range zr.File {
				if file.Name != name {
					if err := out.Copy(file); err != nil {
						t.Fatal(err)
					}
					continue
				}
				w, err := out.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if name == "manifest.json" {
					manifest.ID = "community.another-runner"
					if err = json.NewEncoder(w).Encode(manifest); err != nil {
						t.Fatal(err)
					}
				} else {
					f, err := zr.Open("assets/hint-duck.png")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = io.Copy(w, f); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
			}
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := Inspect(buf.Bytes()); err == nil {
				t.Fatal("invalid package accepted")
			}
		})
	}
}

// Optional verification of a proposed catalog entry against the actual GitHub
// Release asset. Downloads use the same allowlisted client as the device.
func TestPublishedRunnerPreviewInstallsFromCatalog(t *testing.T) {
	path := os.Getenv("MUPI_RUN_PREVIEW_CATALOG_ENTRY")
	if path == "" {
		t.Skip("set MUPI_RUN_PREVIEW_CATALOG_ENTRY to review an official release")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entry CatalogEntry
	if err = json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.ID != "community.mupi-run-native" {
		t.Fatal("unexpected runner ID", entry.ID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pkg, err := NewCatalogService().Download(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	manager := Manager{Root: t.TempDir()}
	app, err := manager.Install(pkg, entry.Permissions)
	if err != nil || app.Runtime != "qtquick-scene" || app.Version != entry.Version {
		t.Fatal(app, err)
	}
}
