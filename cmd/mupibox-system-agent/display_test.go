package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/displayprofile"
)

func writeDisplayTestConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSetDisplayProfileMigratesLegacyWaveshare(t *testing.T) {
	path := writeDisplayTestConfig(t, "dtoverlay=vc4-kms-v3d,noaudio\n"+displayprofile.LegacyWaveshareMarker+"\n"+displayprofile.LegacyWaveshareLine+"\n")
	changed, status, err := setDisplayProfileBlock(path, "waveshare-5-dsi-800x480", false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected legacy config migration to change file")
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if strings.Contains(text, displayprofile.LegacyWaveshareMarker) {
		t.Fatal("legacy marker remained after migration")
	}
	for _, want := range []string{displayprofile.BeginMarker, displayprofile.ProfileTag + "waveshare-5-dsi-800x480", displayprofile.LegacyWaveshareLine, displayprofile.EndMarker} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q after migration:\n%s", want, text)
		}
	}
	if status.ProfileID != "waveshare-5-dsi-800x480" {
		t.Fatalf("wrong profile status: %#v", status)
	}
}

func TestSetDisplayProfileRejectsDifferentExternalDSIOverlay(t *testing.T) {
	const external = "dtoverlay=vc4-kms-dsi-ili9881-7inch"
	path := writeDisplayTestConfig(t, "dtoverlay=vc4-kms-v3d,noaudio\n"+external+"\n")
	changed, _, err := setDisplayProfileBlock(path, "waveshare-5-dsi-800x480", false)
	if err == nil {
		t.Fatal("expected conflicting DSI overlay to be rejected")
	}
	if changed {
		t.Fatal("conflict must not change boot config")
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), external) || strings.Contains(string(raw), displayprofile.BeginMarker) {
		t.Fatalf("external config was modified:\n%s", raw)
	}
}

func TestSetDisplayAutoRemovesOnlyManagedBlock(t *testing.T) {
	const external = "dtoverlay=some-unrelated-overlay"
	path := writeDisplayTestConfig(t, external+"\n"+displayprofile.BeginMarker+"\n"+displayprofile.ProfileTag+"waveshare-5-dsi-800x480\n"+displayprofile.DSI0Tag+"false\n"+displayprofile.LegacyWaveshareLine+"\n"+displayprofile.EndMarker+"\n")
	changed, _, err := setDisplayProfileBlock(path, "auto", false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected managed display block to be removed")
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if !strings.Contains(text, external) {
		t.Fatal("unrelated external config was removed")
	}
	if strings.Contains(text, displayprofile.BeginMarker) || strings.Contains(text, displayprofile.LegacyWaveshareLine) {
		t.Fatalf("managed display block remained:\n%s", text)
	}
}

func TestSetDisplayProfileMigratesLegacyWaveshare43(t *testing.T) {
	path := writeDisplayTestConfig(t, "dtoverlay=vc4-kms-v3d\n"+displayprofile.LegacyWaveshare43Marker+"\n"+displayprofile.LegacyWaveshareLine+"\n")
	changed, status, err := setDisplayProfileBlock(path, "waveshare-4.3-dsi-800x480", false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected legacy 4.3-inch config migration to change file")
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if strings.Contains(text, displayprofile.LegacyWaveshare43Marker) {
		t.Fatal("legacy 4.3-inch marker remained after migration")
	}
	for _, want := range []string{
		displayprofile.BeginMarker,
		displayprofile.ProfileTag + "waveshare-4.3-dsi-800x480",
		"dtoverlay=vc4-kms-dsi-waveshare-800x480",
		displayprofile.EndMarker,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q after migration:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\n"+displayprofile.LegacyWaveshareLine+"\n") {
		t.Fatalf("generic 7-inch overlay remained after 4.3-inch migration:\n%s", text)
	}
	if status.ProfileID != "waveshare-4.3-dsi-800x480" {
		t.Fatalf("wrong profile status: %#v", status)
	}
}

// The installer (configure-waveshare-4.3-dsi.sh) writes the marker, maybe
// the KMS line and the dedicated overlay; choosing the profile in the Admin
// used to fail with "external DSI panel overlay" on exactly that layout.
func TestSetDisplayProfileTakesOverInstallerWaveshare43(t *testing.T) {
	for _, profile := range []string{"waveshare-4.3-dsi-800x480", "waveshare-5-dsi-800x480"} {
		path := writeDisplayTestConfig(t, "[all]\n\n"+displayprofile.LegacyWaveshare43Marker+"\ndtoverlay=vc4-kms-v3d\n"+displayprofile.LegacyWaveshare43Line+"\n")
		changed, status, err := setDisplayProfileBlock(path, profile, false)
		if err != nil || !changed || status.ProfileID != profile {
			t.Fatalf("%s: changed=%v status=%#v err=%v", profile, changed, status, err)
		}
		raw, _ := os.ReadFile(path)
		text := string(raw)
		want, _ := displayprofile.Get(profile)
		if strings.Contains(text, displayprofile.LegacyWaveshare43Marker) || !strings.Contains(text, "dtoverlay=vc4-kms-v3d\n") ||
			strings.Count(text, "dtoverlay=vc4-kms-dsi-") != 1 || !strings.Contains(text, displayprofile.ProfileTag+profile+"\n") ||
			!strings.Contains(text, "dtoverlay="+want.Overlay+"\n") {
			t.Fatalf("%s:\n%s", profile, text)
		}
	}
}

func TestSetDisplayProfileWaveshare8C(t *testing.T) {
	path := writeDisplayTestConfig(t, "dtoverlay=vc4-kms-v3d,noaudio\n"+
		"dtparam=i2c_arm=on\n")
	changed, status, err := setDisplayProfileBlock(path, "waveshare-8-c", false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || status.ProfileID != "waveshare-8-c" {
		t.Fatalf("Waveshare C profile not applied: changed=%v status=%#v", changed, status)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"dtoverlay=vc4-kms-v3d,noaudio",
		"dtparam=i2c_arm=on",
		displayprofile.ProfileTag + "waveshare-8-c",
		"dtoverlay=vc4-kms-dsi-waveshare-panel,8_0_inch",
	} {
		if !strings.Contains(string(raw), line) {
			t.Fatalf("missing line %q from config: %s", line, raw)
		}
	}
	if strings.Count(string(raw), "\ndtoverlay=\n") != 1 || !strings.Contains(string(raw), "dtoverlay=vc4-kms-dsi-waveshare-panel,8_0_inch\ndtoverlay=\n"+displayprofile.EndMarker) {
		t.Fatalf("C scope reset missing or duplicated: %s", raw)
	}
	changed, _, err = setDisplayProfileBlock(path, "waveshare-8-c", false)
	if err != nil || changed {
		t.Fatalf("reapplying C profile should be idempotent: changed=%v err=%v", changed, err)
	}
}

func TestSetWaveshare8CResetIsRemovedOnProfileChange(t *testing.T) {
	const external = "dtparam=i2c_arm=on\n# user's unrelated line\n"
	path := writeDisplayTestConfig(t, external)
	if changed, _, err := setDisplayProfileBlock(path, "waveshare-8-c", false); err != nil || !changed {
		t.Fatalf("C apply failed: changed=%v err=%v", changed, err)
	}
	if changed, _, err := setDisplayProfileBlock(path, "auto", false); err != nil || !changed {
		t.Fatalf("C remove failed: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "dtoverlay=") || !strings.Contains(string(raw), external) {
		t.Fatalf("removed non-managed config: %s / %v", raw, err)
	}
	if changed, _, err := setDisplayProfileBlock(path, "waveshare-8-a", false); err != nil || !changed {
		t.Fatalf("A apply failed: changed=%v err=%v", changed, err)
	}
	raw, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "\ndtoverlay=\n") || !strings.Contains(string(raw), "dtoverlay=vc4-kms-dsi-waveshare-panel-v2,8_0_inch_a") {
		t.Fatalf("A must not contain reset: %s / %v", raw, err)
	}
}

func TestSetDisplayProfileWaveshare8CRejectsExternalA(t *testing.T) {
	const external = "dtoverlay=vc4-kms-dsi-waveshare-panel-v2,8_0_inch_a_4lane"
	path := writeDisplayTestConfig(t, "dtoverlay=vc4-kms-v3d,noaudio\n"+external+"\n")
	changed, _, err := setDisplayProfileBlock(path, "waveshare-8-c", false)
	if err == nil || changed {
		t.Fatalf("external A overlay must not be overwritten: changed=%v err=%v", changed, err)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil || !strings.Contains(string(raw), external) || strings.Contains(string(raw), displayprofile.BeginMarker) {
		t.Fatalf("external A overlay modified: %q (read error %v)", raw, readErr)
	}
}
