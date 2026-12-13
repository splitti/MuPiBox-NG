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
