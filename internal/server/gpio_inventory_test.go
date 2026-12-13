package server

import (
	"mupibox/internal/onoffshim"
	"mupibox/internal/store"
	"strings"
	"testing"
)

func pinStatus(inventory gpioInventory, pin int) string {
	for _, p := range inventory.Pins {
		if p.BCM == pin {
			return p.Status
		}
	}
	return ""
}
func TestGPIOInventoryOnOffAndRC522(t *testing.T) {
	s := store.BoxSettings{}
	raw := strings.Join(onoffshim.ConfigLines, "\n")
	inv := buildGPIOInventory(s, raw, "/boot/config.txt")
	if pinStatus(inv, 4) != "used" || pinStatus(inv, 17) != "used" || len(inv.Conflicts) != 0 {
		t.Fatalf("expected power pins, got %+v", inv.Conflicts)
	}
	s.Buttons.Enabled = true
	s.Buttons.PlayPause = store.GPIOButtonPin{Pin: 17}
	inv = buildGPIOInventory(s, raw, "/boot/config.txt")
	if pinStatus(inv, 17) != "conflict" {
		t.Fatal("missing power-button collision")
	}
	s.Buttons.PlayPause.Pin = 9
	s.RFID.Enabled = true
	s.RFID.SelectedReaderType = "rc522-spi"
	s.RFID.SelectedReaderDevicePath = "/dev/spidev0.0"
	inv = buildGPIOInventory(s, raw, "/boot/config.txt")
	if pinStatus(inv, 9) != "conflict" || pinStatus(inv, 8) != "used" {
		t.Fatalf("missing SPI collision: %+v", inv.Conflicts)
	}
}
