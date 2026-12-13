package store

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAdditionalHostnames(t *testing.T) {
	got, err := AdditionalHostnames(" Box.Heim.Example., music.example, box.heim.example ")
	if err != nil || !reflect.DeepEqual(got, []string{"box.heim.example", "music.example"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, raw := range []string{"*.example.org", "https://box.example", "box.example:8090", "box.example/path", "box", "box..example", "-box.example", "box-.example", "127.0.0.1", "box.example,", "box.example%foo", "box.example\nother.example", strings.Repeat("x", 64) + ".example", strings.Repeat("a.example,", 16) + "b.example"} {
		if _, err := AdditionalHostnames(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if got, err := AdditionalHostnames(""); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestAdditionalHostnamesPersistIndependently(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := BoxSettings{Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	old, err := db.EnsureBoxSettings(defaults)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdditionalHostnames("box.example"); err != nil {
		t.Fatal(err)
	}
	// An unrelated save from a previously loaded configuration cannot
	// restore, remove or otherwise modify the network trust list.
	old.Language = "en"
	if err = db.SaveBoxSettings(old); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadAdditionalHostnames(); err != nil || !reflect.DeepEqual(got, []string{"box.example"}) {
		t.Fatal(got, err)
	}
	if err = db.SaveAdditionalHostnames(""); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveBoxSettings(old); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadAdditionalHostnames(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestAdditionalHostnamesFullBackupAndPortableRestore(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveAdditionalHostnames("source.example"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err = db.Snapshot(backup); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdditionalHostnames("target.example"); err != nil {
		t.Fatal(err)
	}
	if err = db.RestoreContentSnapshot(backup); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadAdditionalHostnames(); err != nil || !reflect.DeepEqual(got, []string{"target.example"}) {
		t.Fatal(got, err)
	}
	if err = db.RestoreSnapshot(backup); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadAdditionalHostnames(); err != nil || !reflect.DeepEqual(got, []string{"source.example"}) {
		t.Fatal(got, err)
	}
}
