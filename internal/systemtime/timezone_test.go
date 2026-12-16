package systemtime

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestValidateAt(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Europe", "Berlin")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("zone"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAt(root, "Europe/Berlin"); err != nil {
		t.Fatalf("expected valid timezone: %v", err)
	}
	for _, name := range []string{"", "../etc/passwd", "/etc/passwd", "Europe/../../etc/passwd", "Not/AZone"} {
		if err := ValidateAt(root, name); err == nil {
			t.Fatalf("expected %q to be rejected", name)
		}
	}
}

func TestCurrentAtPrefersLocaltimeSymlink(t *testing.T) {
	dir := t.TempDir()
	timezone := filepath.Join(dir, "timezone")
	localtime := filepath.Join(dir, "localtime")
	if err := os.WriteFile(timezone, []byte("Etc/UTC\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/share/zoneinfo/Europe/Berlin", localtime); err != nil {
		t.Fatal(err)
	}
	got, err := CurrentAt(localtime, timezone)
	if err != nil || got != "Europe/Berlin" {
		t.Fatalf("got %q, err=%v", got, err)
	}
}

func TestCurrentAtReadsLocaltimeSymlink(t *testing.T) {
	dir := t.TempDir()
	localtime := filepath.Join(dir, "localtime")
	if err := os.Symlink("/usr/share/zoneinfo/America/New_York", localtime); err != nil {
		t.Fatal(err)
	}
	got, err := CurrentAt(localtime, filepath.Join(dir, "missing-timezone"))
	if err != nil || got != "America/New_York" {
		t.Fatalf("got %q, err=%v", got, err)
	}
}

func TestListFromZoneTab(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zone.tab")
	content := "# comment\nDE\t+5230+01322\tEurope/Berlin\nUS\t+404251-0740023\tAmerica/New_York\nDE\t+5230+01322\tEurope/Berlin\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := ListFromZoneTab(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"America/New_York", "Etc/UTC", "Europe/Berlin"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestValidateAtRejectsExternalAlias(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Escape")); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAt(root, "Escape"); err == nil {
		t.Fatal("external timezone alias accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "UTC"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("UTC", filepath.Join(root, "Alias")); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAt(root, "Alias"); err != nil {
		t.Fatal(err)
	}
}
