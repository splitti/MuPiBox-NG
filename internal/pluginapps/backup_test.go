package pluginapps

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDataLimitKnowsOnlySavedFiles(t *testing.T) {
	photo := "20260102T030405.000000000Z-0123456789abcdef.jpg"
	for name, want := range map[string]bool{
		"progress.json": true, "a.b-c_1.json": true, ".admin/settings.json": true, ".admin/permission-grants.json": true,
		"photos/" + photo: true, "originals/" + photo: true, "edited/" + photo: true,
		"": false, ".json": false, "progress.txt": false, "sub/progress.json": false, "../x.json": false, "/x.json": false,
		".admin/qt-runtime-approval.json": false, ".admin/x.json": false, ".restore-x.json.tmp": false,
		"photos/x.jpg": false, "photos/../" + photo: false, "/" + photo: false, "other/" + photo: false, "photos/sub/" + photo: false,
	} {
		if _, _, ok := DataLimit(name); ok != want {
			t.Errorf("%q: %v", name, ok)
		}
	}
}

func TestRestoreDataStaysInTheAppDirectory(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	outside := t.TempDir()
	if err := os.MkdirAll(m.dataDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(m.dataDir(), "community.link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(m.dataDir(), "community.game"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(m.dataDir(), "community.game", ".admin")); err != nil {
		t.Fatal(err)
	}
	if m.RestoreData("community.link", "x.json", []byte("1")) == nil {
		t.Error("a linked data directory was used")
	}
	if m.RestoreData("community.game", ".admin/settings.json", []byte("{}")) == nil {
		t.Error("a linked admin directory was used")
	}
	for name, content := range map[string]string{"x.json": "{", ".admin/qt-runtime-approval.json": "{}", "big.json": strings.Repeat("1", 65537),
		"photos/20260102T030405.000000000Z-0123456789abcdef.jpg": "no image"} {
		if m.RestoreData("community.game", name, []byte(content)) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("files were written outside", entries, err)
	}
}

func TestPackRefusesWhatInstallWouldNotTake(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	dir := filepath.Join(m.appsDir(), "community.game")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("manifest.json", `{"apiVersion":"1","id":"community.game","name":"Game","version":"1.0.0","runtime":"web","entry":"index.html","permissions":[]}`)
	write("index.html", "<!doctype html>")
	write(".disabled", "disabled")
	blob, err := m.Pack("community.game")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&Manager{Root: t.TempDir()}).Install(blob, nil); err != nil {
		t.Fatal(err)
	}
	write("sub/tool.sh", "x")
	if _, err := m.Pack("community.game"); !errors.Is(err, ErrNotPortable) {
		t.Error("strange file:", err)
	}
	if err := os.Remove(filepath.Join(dir, "sub", "tool.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "sub", "x.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Pack("community.game"); !errors.Is(err, ErrNotPortable) {
		t.Error("link:", err)
	}
	if _, err := m.Pack(NotesID); !errors.Is(err, ErrNotPortable) {
		t.Error("Lost Notes:", err)
	}
	if _, err := m.Pack("community.missing"); !errors.Is(err, os.ErrNotExist) {
		t.Error("missing app:", err)
	}
}
