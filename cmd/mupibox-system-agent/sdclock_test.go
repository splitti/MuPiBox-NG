package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplySDOverclockLines(t *testing.T) {
	base := []string{"dtparam=audio=off", "dtparam=sd_poll_once"}
	got := applySDOverclockLines(base, 100)
	if strings.Join(got, "|") != "dtparam=audio=off|dtparam=sd_poll_once|dtparam=sd_overclock=100" {
		t.Fatalf("append without overlays: %v", got)
	}
	// Must land before the first dtoverlay, otherwise the firmware gives it to that overlay.
	withOverlays := []string{"dtparam=audio=off", "dtoverlay=vc4-kms-v3d", "dtparam=i2c_arm=on", "dtoverlay=gpio-shutdown"}
	got = applySDOverclockLines(withOverlays, 100)
	if strings.Join(got, "|") != "dtparam=audio=off|dtparam=sd_overclock=100|dtoverlay=vc4-kms-v3d|dtparam=i2c_arm=on|dtoverlay=gpio-shutdown" {
		t.Fatalf("insert before first overlay: %v", got)
	}
	// A misplaced (old, appended) line is moved, not duplicated.
	got = applySDOverclockLines(append(append([]string{}, withOverlays...), "dtparam=sd_overclock=100"), 75)
	if strings.Join(got, "|") != "dtparam=audio=off|dtparam=sd_overclock=75|dtoverlay=vc4-kms-v3d|dtparam=i2c_arm=on|dtoverlay=gpio-shutdown" {
		t.Fatalf("relocate: %v", got)
	}
	// Before a [section] header as well.
	got = applySDOverclockLines([]string{"arm_64bit=1", "[pi4]", "dtoverlay=x"}, 100)
	if strings.Join(got, "|") != "arm_64bit=1|dtparam=sd_overclock=100|[pi4]|dtoverlay=x" {
		t.Fatalf("before section: %v", got)
	}
	got = applySDOverclockLines(base, 100)
	got = applySDOverclockLines(got, 75)
	if strings.Join(got, "|") != "dtparam=audio=off|dtparam=sd_poll_once|dtparam=sd_overclock=75" {
		t.Fatalf("replace: %v", got)
	}
	got = applySDOverclockLines(append(got, "#dtparam=sd_overclock=50"), 100)
	if strings.Count(strings.Join(got, "\n"), "sd_overclock") != 1 {
		t.Fatalf("duplicates not collapsed: %v", got)
	}
	got = applySDOverclockLines(got, 0)
	if strings.Join(got, "|") != "dtparam=audio=off|dtparam=sd_poll_once" {
		t.Fatalf("remove: %v", got)
	}
}

func TestSetSDOverclockFileAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("arm_64bit=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setSDOverclock(path, 100); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "arm_64bit=1\ndtparam=sd_overclock=100\n" {
		t.Fatalf("content: %q", raw)
	}
	if err := setSDOverclock(path, 0); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != "arm_64bit=1\n" {
		t.Fatalf("content after removal: %q", raw)
	}
	for _, bad := range []int{-1, 50, 150, 208} {
		if err := setSDOverclock(path, bad); err == nil {
			t.Fatalf("value %d must be rejected", bad)
		}
	}
}
