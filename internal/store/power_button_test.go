package store

import (
	"strings"
	"testing"
)

func TestStandalonePowerButtonValidationAndLEDIndependence(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: DisplaySettings{Brightness: 80}})
	base.PowerButton = PowerButtonSettings{Enabled: true, Pin: 3}
	base.Buttons.Enabled = false
	base.Buttons.PowerLED = GPIOLEDSettings{Enabled: true, Pin: 13}
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatalf("power LED must work without other buttons: %v", err)
	}
	base.Buttons.PowerLED.Pin = 3
	if err := ValidateBoxSettings(base); err == nil || !strings.Contains(err.Error(), "both") {
		t.Fatalf("GPIO collision not detected: %v", err)
	}
	base.Buttons.PowerLED.Pin = 13
	base.MuPiHAT.Enabled = true
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("power button with MuPiHAT allowed")
	}
	base.MuPiHAT.Enabled = false
	base.OnOffShim.Enabled = true
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("power button with SHIM allowed")
	}
	base.OnOffShim.Enabled = false
	base.PowerButton.Pin = 60
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("invalid GPIO accepted")
	}
}
