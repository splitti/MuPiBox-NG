package server

import (
	"mupibox/internal/store"
	"testing"
)

func TestSmartHomeMQTTClassicBatteryState(t *testing.T) {
	settings := store.MuPiHATSettings{BatteryWarningEnabled: true, BatteryWarningPercent: 20, BatteryAutoShutdownEnabled: true, BatteryShutdownPercent: 5}
	percent := 10
	hat := MuPiHATStatus{HardwareAvailable: true, BatteryPresent: true, BatteryPercent: &percent}
	if got := mqttClassicBatteryState(settings, hat); got != "LOW" {
		t.Fatal(got)
	}
	percent = 5
	if got := mqttClassicBatteryState(settings, hat); got != "SHUTDOWN" {
		t.Fatal(got)
	}
	hat.ExternalPower = true
	if got := mqttClassicBatteryState(settings, hat); got != "OK" {
		t.Fatal(got)
	}
	hat.BatteryPresent = false
	if got := mqttClassicBatteryState(settings, hat); got != "" {
		t.Fatal(got)
	}
}
