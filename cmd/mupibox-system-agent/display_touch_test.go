package main

import (
	"mupibox/internal/displayprofile"
	"os"
	"strings"
	"testing"
)

func TestIndependentTouchRotationPreservesOtherOverlayParameters(t *testing.T) {
	original := []string{"[all]", "dtoverlay=vc4-kms-dsi-7inch,dsi0,noaudio,sizex=800"}
	modified, err := setTouchRotationBootLines(original, 180)
	if err != nil {
		t.Fatal(err)
	}
	want := "dtoverlay=vc4-kms-dsi-7inch,dsi0,noaudio,sizex=800,invx,invy"
	if modified[1] != want {
		t.Fatalf("got %q want %q", modified[1], want)
	}
	if rotation, ok := touchRotationInBootLines(modified); !ok || rotation != 180 {
		t.Fatalf("rotation %d available %v", rotation, ok)
	}
	repeated, err := setTouchRotationBootLines(modified, 180)
	if err != nil || repeated[1] != want {
		t.Fatalf("repeat %q %v", repeated[1], err)
	}
	restored, err := setTouchRotationBootLines(modified, 0)
	if err != nil || restored[1] != original[1] {
		t.Fatalf("restore %q %v", restored[1], err)
	}
	if _, err := setTouchRotationBootLines(original, 90); err == nil {
		t.Fatal("90° is unsupported")
	}
	if _, err := setTouchRotationBootLines([]string{"dtoverlay=vc4-kms-dsi-other"}, 180); err == nil {
		t.Fatal("must not modify unknown display")
	}
	if _, err := setTouchRotationBootLines(append(original, original[1]), 180); err == nil {
		t.Fatal("must not modify ambiguous duplicate overlays")
	}
}

func TestManagedDisplayProfileKeepsTouchInversionAcrossReapply(t *testing.T) {
	initial := "[all]\n" + displayprofile.BeginMarker + "\n" + displayprofile.ProfileTag + "waveshare-5-dsi-800x480\n" + displayprofile.DSI0Tag + "false\ndtoverlay=vc4-kms-dsi-7inch,invx,invy\n" + displayprofile.EndMarker + "\n"
	path := writeDisplayTestConfig(t, initial)
	if _, _, err := setDisplayProfileBlock(path, "waveshare-5-dsi-800x480", false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "dtoverlay=vc4-kms-dsi-7inch") != 1 || !strings.Contains(string(raw), "dtoverlay=vc4-kms-dsi-7inch,invx,invy") {
		t.Fatalf("reapplying profile lost touch inversion: %s", raw)
	}
}
