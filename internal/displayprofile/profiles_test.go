package displayprofile

import (
	"strings"
	"testing"
)

func TestProfileIDsUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, profile := range List() {
		if profile.ID == "" {
			t.Fatal("profile with empty ID")
		}
		if seen[profile.ID] {
			t.Fatalf("duplicate profile ID %q", profile.ID)
		}
		seen[profile.ID] = true
	}
}

func TestConfigLines(t *testing.T) {
	auto, _ := Get("auto")
	if got := ConfigLines(auto, false); len(got) != 0 {
		t.Fatalf("auto profile must not add boot lines: %#v", got)
	}
	waveshare, ok := Get("waveshare-5-dsi-800x480")
	if !ok {
		t.Fatal("Waveshare reference profile missing")
	}
	if got := ConfigLines(waveshare, false); len(got) != 1 || got[0] != "dtoverlay=vc4-kms-dsi-7inch" {
		t.Fatalf("unexpected Waveshare config: %#v", got)
	}
	if got := ConfigLines(waveshare, true); len(got) != 1 || got[0] != "dtoverlay=vc4-kms-dsi-7inch,dsi0" {
		t.Fatalf("unexpected DSI0 config: %#v", got)
	}
}

func TestSelection(t *testing.T) {
	lines := strings.Split(`dtoverlay=vc4-kms-v3d,noaudio
# BEGIN MUPIBOX-NG DISPLAY PROFILE
# profile=waveshare-5-dsi-800x480
# dsi0=true
dtoverlay=vc4-kms-dsi-7inch,dsi0
# END MUPIBOX-NG DISPLAY PROFILE
`, "\n")
	id, dsi0, managed := Selection(lines)
	if !managed || !dsi0 || id != "waveshare-5-dsi-800x480" {
		t.Fatalf("unexpected selection: id=%q dsi0=%v managed=%v", id, dsi0, managed)
	}
}

func TestLegacySelectionAndStrip(t *testing.T) {
	split := func(s string) []string { return strings.Split(s, "\n") }
	for name, tc := range map[string]struct {
		config, profile, stripped string
	}{
		"5 inch":              {"a\n" + LegacyWaveshareMarker + "\n" + LegacyWaveshareLine + "\nb", "waveshare-5-dsi-800x480", "a\nb"},
		"4.3 inch, old":       {LegacyWaveshare43Marker + "\n" + LegacyWaveshareLine, "waveshare-4.3-dsi-800x480", ""},
		"4.3 inch, installer": {"[all]\n\n" + LegacyWaveshare43Marker + "\n" + LegacyWaveshare43Line, "waveshare-4.3-dsi-800x480", "[all]\n"},
		"4.3 inch, with KMS":  {LegacyWaveshare43Marker + "\ndtoverlay=vc4-kms-v3d\n" + LegacyWaveshare43Line + "\nb", "waveshare-4.3-dsi-800x480", "dtoverlay=vc4-kms-v3d\nb"},
		"5 inch, 4.3 panel":   {LegacyWaveshareMarker + "\n" + LegacyWaveshare43Line, "", LegacyWaveshare43Line},
		"marker only":         {"a\n" + LegacyWaveshare43Marker + "\nb", "", "a\nb"},
		"unrelated":           {"dtoverlay=vc4-kms-v3d\n" + LegacyWaveshareLine, "", "dtoverlay=vc4-kms-v3d\n" + LegacyWaveshareLine},
	} {
		t.Run(name, func(t *testing.T) {
			profile, ok := LegacySelection(split(tc.config))
			if profile != tc.profile || ok != (tc.profile != "") {
				t.Fatalf("LegacySelection = %q, %v; want %q", profile, ok, tc.profile)
			}
			stripped, _ := StripLegacy(split(tc.config))
			if got := strings.Join(stripped, "\n"); got != tc.stripped {
				t.Fatalf("StripLegacy = %q, want %q", got, tc.stripped)
			}
		})
	}
}

func TestWaveshare8CProfile(t *testing.T) {
	profile, ok := Get("waveshare-8-c")
	if !ok {
		t.Fatal("Waveshare 8-inch C profile missing")
	}
	if !profile.Tested || profile.Resolution != "1280×800" {
		t.Fatalf("unexpected C profile metadata: %#v", profile)
	}
	if got := ConfigLines(profile, false); len(got) != 2 || got[0] != "dtoverlay=vc4-kms-dsi-waveshare-panel,8_0_inch" || got[1] != "dtoverlay=" {
		t.Fatalf("unexpected C overlay: %#v", got)
	}
	if profile.SupportsDSI0 {
		t.Fatal("C profile must not offer the unverified DSI0 option")
	}
	for _, id := range []string{"waveshare-8-a", "waveshare-8-a-4lane"} {
		a, ok := Get(id)
		if !ok || a.Overlay != "vc4-kms-dsi-waveshare-panel-v2" {
			t.Fatalf("existing A profile was altered: %q: %#v", id, a)
		}
		if got := ConfigLines(a, false); len(got) != 1 {
			t.Fatalf("A profile unexpectedly contains C scope reset: %#v", got)
		}
	}
}
