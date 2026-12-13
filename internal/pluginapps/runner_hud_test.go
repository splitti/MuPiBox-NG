package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const validRunnerHUD = `{"version":1,"cards":[
{"kind":"meters","x":326,"y":9,"width":120,"height":48,"background":"#e6182e28","border":"#9ce9daa3","valueColor":"#ffffff","labelColor":"#aaf4df","accentColor":"#ffd268","valueSize":24,"labelSize":10},
{"kind":"notes","x":453,"y":9,"width":85,"height":48,"background":"#e6182e28","border":"#9ce9daa3","valueColor":"#ffffff","labelColor":"#aaf4df","accentColor":"#ffd268","valueSize":24,"labelSize":10},
{"kind":"record","x":545,"y":9,"width":115,"height":48,"background":"#e6182e28","border":"#9ce9daa3","valueColor":"#ffdc7d","labelColor":"#eaf8ff","accentColor":"#ffd268","valueSize":18,"labelSize":10}
]}`

func TestRunnerHUDValidatedAndBounded(t *testing.T) {
	if err := ValidateRunnerHUD([]byte(validRunnerHUD)); err != nil {
		t.Fatalf("valid three-counter HUD rejected: %v", err)
	}
	cases := map[string]string{
		"unknown-code-field":    strings.Replace(validRunnerHUD, `"kind":"meters"`, `"kind":"meters","onClicked":"Qt.quit()"`, 1),
		"unknown-qml-field":     strings.Replace(validRunnerHUD, `"kind":"meters"`, `"kind":"meters","source":"file:///etc/shadow"`, 1),
		"duplicate-counter":     strings.Replace(validRunnerHUD, `"kind":"record"`, `"kind":"meters"`, 1),
		"unknown-kind":          strings.Replace(validRunnerHUD, `"kind":"record"`, `"kind":"debug"`, 1),
		"too-many-cards":        strings.Replace(validRunnerHUD, `"cards":[`, `"cards":[{},`, 1),
		"wrong-version":         strings.Replace(validRunnerHUD, `"version":1`, `"version":2`, 1),
		"offscreen":             strings.Replace(validRunnerHUD, `"x":326`, `"x":799`, 1),
		"over-back-button":      strings.Replace(validRunnerHUD, `"x":326`, `"x":0`, 1),
		"over-statusbar":        strings.Replace(validRunnerHUD, `"y":9`, `"y":100`, 1),
		"huge-card":             strings.Replace(validRunnerHUD, `"width":120`, `"width":400`, 1),
		"overlap":               strings.Replace(validRunnerHUD, `"x":453`, `"x":420`, 1),
		"bad-colors":            strings.Replace(validRunnerHUD, `"#e6182e28"`, `"javascript:evil"`, 1),
		"bad-font":              strings.Replace(validRunnerHUD, `"valueSize":24`, `"valueSize":250`, 1),
		"noninteger-coordinate": strings.Replace(validRunnerHUD, `"x":326`, `"x":326.5`, 1),
		"trailing":              validRunnerHUD + " {}",
		"oversized":             validRunnerHUD + strings.Repeat(" ", 4096),
		"empty":                 "",
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateRunnerHUD([]byte(payload)); err == nil {
				t.Fatal("unsafe HUD accepted")
			}
		})
	}
}

// A rejected layout must not replace a previously installed good package.
func TestRunnerHUDUpdateAndRejectRollback(t *testing.T) {
	current := os.Getenv("MUPI_RUN_PREVIEW_PACKAGE")
	previous := os.Getenv("MUPI_RUN_PREVIEW_PREVIOUS_PACKAGE")
	if current == "" || previous == "" {
		t.Skip("set current and previous package paths to test cross-version update")
	}
	oldBytes, err := os.ReadFile(previous)
	if err != nil {
		t.Fatal(err)
	}
	newBytes, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	m := Manager{Root: t.TempDir()}
	oldManifest, err := Inspect(oldBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Install(oldBytes, oldManifest.Permissions); err != nil {
		t.Fatal(err)
	}
	if err = m.StorageSet(oldManifest.ID, "bestMeters", json.RawMessage("2345")); err != nil {
		t.Fatal(err)
	}
	if err = m.StorageSet(oldManifest.ID, "volumeLevels", json.RawMessage(`{"music":30,"effects":20}`)); err != nil {
		t.Fatal(err)
	}
	newManifest, err := Inspect(newBytes)
	if err != nil {
		t.Fatal(err)
	}
	if oldManifest.ID != newManifest.ID || oldManifest.Version == newManifest.Version {
		t.Fatalf("expected same app ID with version increment: %s %s", oldManifest.Version, newManifest.Version)
	}
	if _, err = m.Install(newBytes, newManifest.Permissions); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"bestMeters": "2345", "volumeLevels": `{"music":30,"effects":20}`} {
		data, err := m.StorageGet(oldManifest.ID, key)
		if err != nil || string(data) != want {
			t.Fatalf("%s lost after app update: %q %v", key, data, err)
		}
	}
	path, err := m.File(oldManifest.ID, RunnerHUDAsset)
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateRunnerHUD(config); err != nil {
		t.Fatal(err)
	}

	// Preserve every other archived member's bytes, replacing only HUD JSON.
	zipped, err := zip.NewReader(bytes.NewReader(newBytes), int64(len(newBytes)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range zipped.File {
		if entry.Name != RunnerHUDAsset {
			if err = writer.Copy(entry); err != nil {
				t.Fatal(err)
			}
			continue
		}
		file, err := writer.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.Write([]byte(strings.Replace(validRunnerHUD, `"x":326`, `"x":0`, 1)))
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Inspect(out.Bytes()); err == nil {
		t.Fatal("malformed runner HUD accepted during install")
	}
	if _, err = m.Install(out.Bytes(), newManifest.Permissions); err == nil {
		t.Fatal("bad update accepted")
	}
	installed, err := m.Lookup(oldManifest.ID)
	if err != nil || installed.Version != newManifest.Version {
		t.Fatalf("bad update replaced good installed app: %+v %v", installed, err)
	}
}
