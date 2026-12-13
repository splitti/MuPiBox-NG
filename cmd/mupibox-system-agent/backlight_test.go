package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeBacklightFixture(t *testing.T, dir, name, max, brightness string, withPower bool) string {
	t.Helper()
	device := filepath.Join(dir, name)
	if err := os.MkdirAll(device, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, value := range map[string]string{
		"max_brightness":    max,
		"brightness":        brightness,
		"actual_brightness": brightness,
	} {
		if err := os.WriteFile(filepath.Join(device, file), []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if withPower {
		if err := os.WriteFile(filepath.Join(device, "bl_power"), []byte("0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return device
}

func TestSetDisplayBacklightUsesPowerControlAndRestoresBrightness(t *testing.T) {
	root := t.TempDir()
	device := writeBacklightFixture(t, root, "panel0", "255", "255", true)

	off, err := setDisplayBacklightAt(root, "off", 80)
	if err != nil {
		t.Fatal(err)
	}
	if !off.HardwareAvailable || len(off.Devices) != 1 || !off.Devices[0].PowerControl {
		t.Fatalf("unexpected off status: %+v", off)
	}
	if got, _ := readBacklightInt(filepath.Join(device, "bl_power")); got != 4 {
		t.Fatalf("bl_power=%d, want 4", got)
	}
	if got, _ := readBacklightInt(filepath.Join(device, "brightness")); got != 0 {
		t.Fatalf("brightness=%d, want 0 while powered off", got)
	}

	if _, err = setDisplayBacklightAt(root, "on", 80); err != nil {
		t.Fatal(err)
	}
	if got, _ := readBacklightInt(filepath.Join(device, "brightness")); got != 204 {
		t.Fatalf("brightness=%d, want 204", got)
	}
	if got, _ := readBacklightInt(filepath.Join(device, "bl_power")); got != 0 {
		t.Fatalf("bl_power=%d, want 0", got)
	}
}

func TestSetDisplayBacklightFallsBackToBrightnessZero(t *testing.T) {
	root := t.TempDir()
	device := writeBacklightFixture(t, root, "panel0", "100", "75", false)

	status, err := setDisplayBacklightAt(root, "off", 75)
	if err != nil {
		t.Fatal(err)
	}
	if !status.HardwareAvailable || status.Devices[0].PowerControl {
		t.Fatalf("unexpected status: %+v", status)
	}
	if got, _ := readBacklightInt(filepath.Join(device, "brightness")); got != 0 {
		t.Fatalf("brightness=%d, want 0", got)
	}
}

func TestSetDisplayBacklightNoHardwareIsNotAnError(t *testing.T) {
	status, err := setDisplayBacklightAt(filepath.Join(t.TempDir(), "missing"), "off", 80)
	if err != nil {
		t.Fatal(err)
	}
	if status.HardwareAvailable {
		t.Fatalf("expected no hardware, got %+v", status)
	}
}

func TestSetDisplayBacklightValidatesInput(t *testing.T) {
	root := t.TempDir()
	if _, err := setDisplayBacklightAt(root, "sleep", 80); err == nil {
		t.Fatal("expected invalid power error")
	}
	if _, err := setDisplayBacklightAt(root, "on", 0); err == nil {
		t.Fatal("expected invalid brightness error")
	}
}
