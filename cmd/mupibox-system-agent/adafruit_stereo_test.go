package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdafruitStereoBootBlockCanBeAddedRemovedIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "dtparam=audio=on\ndtoverlay=vc4-kms-v3d\ndtparam=spi=on\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := setAdafruitStereoAudioBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("enable=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	for _, line := range []string{adafruitStereoAudioBeginMarker, "dtparam=i2s=on", "dtoverlay=max98357a", adafruitStereoAudioEndMarker} {
		if !strings.Contains(string(raw), line) {
			t.Fatalf("missing %s: %s", line, raw)
		}
	}
	if strings.Contains(string(raw), "sdmode-pin=16") {
		t.Fatal("MuPiHAT-specific pin unexpectedly configured")
	}
	changed, err = setAdafruitStereoAudioBlock(path, true)
	if err != nil || changed {
		t.Fatalf("repeat enable=%v err=%v", changed, err)
	}
	changed, err = setAdafruitStereoAudioBlock(path, false)
	if err != nil || !changed {
		t.Fatalf("disable=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != original {
		t.Fatalf("unrelated config changed: %s", raw)
	}
	changed, err = setAdafruitStereoAudioBlock(path, false)
	if err != nil || changed {
		t.Fatalf("repeat disable=%v err=%v", changed, err)
	}
}

func TestAdafruitStereoRefusesMuPiHATOrManuallyOwnedOverlay(t *testing.T) {
	cases := []string{
		mupihatAudioBeginMarker + "\ndtoverlay=max98357a,sdmode-pin=16\n" + mupihatAudioEndMarker + "\n",
		"dtoverlay=max98357a\n",
		"# BEGIN OTHER VENDOR\ndtoverlay=max98357a,sdmode-pin=25\n# END OTHER VENDOR\n",
	}
	for _, original := range cases {
		path := filepath.Join(t.TempDir(), "config.txt")
		if err := os.WriteFile(path, []byte(original), 0644); err != nil {
			t.Fatal(err)
		}
		changed, err := setAdafruitStereoAudioBlock(path, true)
		if err == nil || changed {
			t.Fatalf("overlay conflict not rejected (%q): changed=%v err=%v", original, changed, err)
		}
		raw, _ := os.ReadFile(path)
		if string(raw) != original {
			t.Fatalf("conflicting config modified: %s", raw)
		}
	}
}

func TestAdafruitStereoRefusesMalformedManagedBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := adafruitStereoAudioBeginMarker + "\ndtoverlay=max98357a\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := setAdafruitStereoAudioBlock(path, false); err == nil {
		t.Fatal("incomplete marker should not be removed")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != original {
		t.Fatal("malformed config modified")
	}
}

func TestAdafruitStereoAsoundRateManagedSeparatelyFromMuPiHAT(t *testing.T) {
	path := filepath.Join(t.TempDir(), "asound.conf")
	original := "pcm.!default { type plug slave.pcm \"hw:1,0\" }\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	begin := "# BEGIN MUPIBOX-NG ADAFRUIT STEREO ASOUND"
	end := "# END MUPIBOX-NG ADAFRUIT STEREO ASOUND"
	changed, err := setManagedAsoundRateBlock(path, begin, end, true)
	if err != nil || !changed {
		t.Fatalf("enable=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "defaults.pcm.dmix.rate 44100") {
		t.Fatal("missing 44.1 kHz dmix rate")
	}
	changed, err = setManagedAsoundRateBlock(path, begin, end, true)
	if err != nil || changed {
		t.Fatalf("repeat enable=%v err=%v", changed, err)
	}
	changed, err = setManagedAsoundRateBlock(path, begin, end, false)
	if err != nil || !changed {
		t.Fatalf("disable=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != original {
		t.Fatalf("unrelated asound settings modified: %s", raw)
	}
}

func TestAdafruitStereoAsoundDoesNotOverrideConflictingMixerRate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "asound.conf")
	original := "defaults.pcm.dmix.rate 48000\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := setManagedAsoundRateBlock(path, "# BEGIN ADAFRUIT", "# END ADAFRUIT", true); err == nil {
		t.Fatal("conflicting dmix rate was overwritten")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != original {
		t.Fatal("conflicting asound content modified")
	}
}

func TestMuPiHATCannotOverwriteAdafruitManagedOverlay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "dtparam=audio=off\n" + adafruitStereoAudioBeginMarker + "\ndtparam=i2s=on\ndtoverlay=max98357a\n" + adafruitStereoAudioEndMarker + "\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := setMuPiHATAudioBlock(path, true); err == nil {
		t.Fatal("MuPiHAT activated over an existing Adafruit I2S bonnet")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != original {
		t.Fatal("overwritten Adafruit config")
	}
}
