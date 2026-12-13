package telemetry

import (
	"os"

	"mupibox/internal/store"
	"testing"
)

func TestOutputRouteCategoryNoAddresses(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"", "local"}, {"local", "local"}, {"bluetooth:AA:BB:CC:DD:EE:FF", "bluetooth"},
		{"ma:spotify-private-player-123", "music-assistant"}, {"http://example.com/private", "unknown"},
	} {
		if got := groupAudioRoute(tc.raw); got != tc.want {
			t.Errorf("route %q => %q expected %q", tc.raw, got, tc.want)
		}
	}
}
func TestSoundcardBuckets(t *testing.T) {
	for _, tc := range []struct {
		diet, boot, alsa string
		mupi             bool
		want             string
	}{
		{"hifiberry-dac", "", "", false, "hifiberry"},
		{"rpi-bcm2835-hdmi", "", "", false, "hdmi"},
		{"rpi-bcm2835-3.5mm", "", "", false, "analog"},
		{"usb-dac", "", "", false, "usb"},
		{"rpi-bcm2835-hdmi", "", "", true, "mupihat"},
		{"", "dtoverlay=hifiberry-dac", "", false, "hifiberry"},
		{"", "# BEGIN MUPIBOX-NG MUPIHAT AUDIO\ndtoverlay=max98357a", "", false, "mupihat"},
		{"", "", "", false, "unknown"},
		{"", "#dtoverlay=hifiberry-dac", "hifiberry", false, "unknown"},
		{"rpi-bcm2835-hdmi", "dtoverlay=hifiberry-dac", "hifiberry", false, "hdmi"},
	} {
		if got := classifyPrimarySoundCard(tc.diet, tc.boot, tc.mupi); got != tc.want {
			t.Errorf("soundcard %q %q => %q expected %q", tc.diet, tc.boot, got, tc.want)
		}
	}
}
func TestHardwareSwitchesUseExistingNGSettings(t *testing.T) {
	for _, tc := range []struct {
		shim, hat         bool
		wantShim, wantHat string
	}{
		{false, false, "no", "no"},
		{true, false, "yes", "no"},
		{false, true, "no", "yes"},
	} {
		cfg := store.BoxSettings{}
		cfg.OnOffShim.Enabled = tc.shim
		cfg.MuPiHAT.Enabled = tc.hat
		shim, hat := hardwareSwitchStates(cfg)
		if shim != tc.wantShim || hat != tc.wantHat {
			t.Errorf("hardware settings shim=%v hat=%v returned %s %s, want %s %s",
				tc.shim, tc.hat, shim, hat, tc.wantShim, tc.wantHat)
		}
	}
	// Without any loaded NG box settings, we cannot safely infer hardware.
	s := New(t.TempDir())
	out := s.soundSetup()
	if out.OnOffSHIM != "unknown" || out.MuPiHAT != "unknown" {
		t.Errorf("unconfigured hardware must be unknown: %#v", out)
	}
}
func TestOldConsentIsRevokedAndQueuedForDeletion(t *testing.T) {
	s := New(t.TempDir())
	old := `{"enabled":true,"consent_version":"2026-11-07-v1","token":"legacy-secret"}`
	if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status()
	if err != nil || st.Enabled || !st.PendingDeletion {
		t.Fatalf("should revoke prior consent: %#v %v", st, err)
	}
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	p, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.PendingDeleteTokens) != 1 || p.PendingDeleteTokens[0] != "legacy-secret" || p.Token == "legacy-secret" {
		t.Fatalf("old records must remain queued: %#v", p)
	}
}

func TestConfiguredSoundCardOverridesPlaybackRoute(t *testing.T) {
	// Reproduces test-device: DietPi may still say onboard headphones, while NG
	// explicitly configured MAX98357A and selects Bluetooth for playback.
	if got := groupAudioRoute("bluetooth:AA:BB:CC:DD:EE:FF"); got != "bluetooth" {
		t.Fatal(got)
	}
	fallback := classifyPrimarySoundCard("rpi-bcm2835-3.5mm", "", false)
	if fallback != "analog" {
		t.Fatal(fallback)
	}
	primary := configuredLocalAudioDevice("alsa/dmix:CARD=MAX98357A,DEV=0", true, fallback)
	if primary != "mupihat" {
		t.Fatalf("test-device configured soundcard must be mupihat, got %q", primary)
	}
	if category := configuredAudioCategory(primary, "other"); category != "i2s" {
		t.Fatalf("expected I²S, got %q", category)
	}
}
func TestConfiguredSoundCardClasses(t *testing.T) {
	for _, item := range []struct {
		device string
		hat    bool
		want   string
	}{
		{"alsa/dmix:CARD=MAX98357A,DEV=0", false, "i2s-other"},
		{"alsa/dmix:CARD=MAX98357A,DEV=0", true, "mupihat"},
		{"alsa/dmix:CARD=sndrpihifiberry,DEV=0", false, "hifiberry"},
		{"alsa/hdmi:CARD=vc4hdmi0,DEV=0", false, "hdmi"},
		{"alsa/default", false, "analog"},
	} {
		fallback := "unknown"
		if item.device == "alsa/default" {
			fallback = "analog"
		}
		got := configuredLocalAudioDevice(item.device, item.hat, fallback)
		if got != item.want {
			t.Errorf("%q => %q, expected %q", item.device, got, item.want)
		}
	}
}
