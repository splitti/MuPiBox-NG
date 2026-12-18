package main

import "testing"

func TestDietPiRPiSoundCardOptionsAreScopedToSoundCardMenu(t *testing.T) {
	raw := "			# RPi\n" +
		"			'extreme' ': 2000 MHz overclock'\n" +
		"elif [[ $G_WHIP_RETURNED_VALUE == 'Sound card' ]]; then\n" +
		"			# RPi\n" +
		"			'rpi-bcm2835-auto' ': Onboard HDMI if plugged, else 3.5mm'\n" +
		"			'hifiberry-dac' ': HiFiBerry DAC / MiniAmp'\n" +
		"			'hifiberry-dac8x' ': HiFiBerry DAC8x'\n" +
		"			# Odroid C1/C2 legacy image\n" +
		"			'default' ': HDMI'\n"

	got := dietPiRPiSoundCardOptions(raw, 4)
	if len(got) != 2 {
		t.Fatalf("expected only Pi 4 audio entries, got %#v", got)
	}
	if got[0].ID != "rpi-bcm2835-auto" || got[1].ID != "hifiberry-dac" {
		t.Fatalf("unexpected options: %#v", got)
	}
	for _, option := range got {
		if option.ID == "extreme" || option.ID == "default" || option.ID == "hifiberry-dac8x" {
			t.Fatalf("non-audio or Pi-5-only option leaked into Pi 4 list: %#v", option)
		}
	}
}

func TestDietPiRPiSoundCardOptionsPi5FiltersAnalogueAddsDAC8x(t *testing.T) {
	raw := "elif [[ $G_WHIP_RETURNED_VALUE == 'Sound card' ]]; then\n" +
		"			# RPi\n" +
		"			'rpi-bcm2835-auto' ': Auto'\n" +
		"			'rpi-bcm2835-3.5mm' ': Analogue'\n" +
		"			'rpi-bcm2835-hdmi' ': HDMI'\n" +
		"			'hifiberry-dac8x' ': HiFiBerry DAC8x'\n" +
		"			# Odroid C1/C2 legacy image\n"

	got := dietPiRPiSoundCardOptions(raw, 5)
	if len(got) != 2 || got[0].ID != "rpi-bcm2835-hdmi" || got[1].ID != "hifiberry-dac8x" {
		t.Fatalf("unexpected Pi 5 options: %#v", got)
	}
}

// Issue #64: "hifiberry-dac" was shown as selected, but the overlay was not in
// the boot config and selecting it again did nothing.
func TestSoundCardOverlayMissingRepeatsAnInterruptedSetup(t *testing.T) {
	for _, tc := range []struct {
		name, id, config string
		missing          bool
	}{
		{"selected but never written", "hifiberry-dac", "dtparam=audio=off\ndtoverlay=vc4-kms-v3d,noaudio\n", true},
		{"applied", "hifiberry-dac", "dtparam=audio=off\n  dtoverlay=hifiberry-dac\n", false},
		{"applied with parameters", "hifiberry-dacplus-std", "dtoverlay=hifiberry-dacplus-std,slave\n", false},
		{"commented out", "hifiberry-dac", "#dtoverlay=hifiberry-dac\n", true},
		{"another card with the same prefix", "hifiberry-dac", "dtoverlay=hifiberry-dacplus-std\n", true},
		{"equalizer variant", "hifiberry-dac-eq", "dtoverlay=hifiberry-dac\n", false},
		{"conversion variant", "hifiberry-dac-plug", "dtoverlay=hifiberry-dac\n", false},
		{"Raspberry Pi DAC", "rpi-dac", "dtparam=audio=off\n", true},
		{"onboard audio has no overlay", "rpi-bcm2835-3.5mm", "dtparam=audio=on\n", false},
		{"USB", "usb-dac", "dtparam=audio=off\n", false},
		{"detected card", "hw:1,0", "dtparam=audio=off\n", false},
		{"disabled", "none", "dtparam=audio=off\n", false},
		{"boot config not readable", "hifiberry-dac", "", false},
	} {
		if got := soundCardOverlayMissing(tc.id, tc.config); got != tc.missing {
			t.Errorf("%s: missing = %t, want %t", tc.name, got, tc.missing)
		}
	}
}
