package pluginapps

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func statusManifest(block string) Manifest {
	var a Manifest
	raw := `{"apiVersion":"1","id":"community.lamp","name":"Lamp","version":"1.0.0","runtime":"web","entry":"index.html","permissions":[],"statusBar":` + block + `}`
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		panic(err)
	}
	return a
}

func TestStatusBarDeclaration(t *testing.T) {
	assets := map[string]bool{"index.html": true}
	good := `{"icons":[{"id":"main","symbol":"light","label":"Lampe"}],"tap":{"type":"open"},"longPress":{"type":"info"}}`
	if err := validateManifest(statusManifest(good), assets, false); err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]string{
		"no icon":            `{"icons":[]}`,
		"unknown symbol":     `{"icons":[{"id":"a","symbol":"x","label":"A"}]}`,
		"twice":              `{"icons":[{"id":"a","symbol":"star","label":"A"},{"id":"a","symbol":"star","label":"B"}]}`,
		"newline":            `{"icons":[{"id":"a","symbol":"star","label":"A\nB"}]}`,
		"direction override": `{"icons":[{"id":"a","symbol":"star","label":"A\u202eB"}]}`,
		"own action":         `{"icons":[{"id":"a","symbol":"star","label":"A"}],"tap":{"type":"shell","command":"reboot"}}`,
		"no permission":      `{"icons":[{"id":"a","symbol":"star","label":"A"}],"tap":{"type":"homeassistant","target":"t","command":"toggle"}}`,
	} {
		if validateManifest(statusManifest(block), assets, false) == nil {
			t.Error(name)
		}
	}
}

func TestStatusBarApprovalIsOffAndBoundToTheDeclaration(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	dir := filepath.Join(m.appsDir(), "community.lamp")
	install := func(label string) App {
		a := statusManifest(`{"icons":[{"id":"main","symbol":"light","label":"` + label + `"}]}`)
		raw, _ := json.Marshal(a)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		app, err := m.Lookup("community.lamp")
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	app := install("Lampe")
	if _, ok := m.StatusBarGrantFor(app); ok {
		t.Fatal("approved without anyone approving")
	}
	if m.SetStatusBarGrant(app.ID, "something else", true, nil) == nil {
		t.Fatal("approved a declaration nobody saw")
	}
	if err := m.SetStatusBarGrant(app.ID, app.StatusBar.Fingerprint(), true, []string{"kid-1"}); err != nil {
		t.Fatal(err)
	}
	if grant, ok := m.StatusBarGrantFor(app); !ok || len(grant.Profiles) != 1 {
		t.Fatal("approval lost")
	}
	// Saving the presentation leaves the approval alone.
	if _, err := m.SetSettings(app.ID, app.Settings); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.StatusBarGrantFor(app); !ok {
		t.Fatal("presentation save withdrew the approval")
	}
	if _, ok := m.StatusBarGrantFor(install("Other")); ok {
		t.Fatal("an update kept the old approval")
	}
	app = install("Lampe")
	if err := m.Remove(app.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.StatusBarGrantFor(install("Lampe")); ok {
		t.Fatal("approval survived removal")
	}
}
