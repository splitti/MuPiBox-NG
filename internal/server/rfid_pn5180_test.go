package server

import (
	"testing"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// The PN5180's two lines must not collide with anything else on the header.
func TestPN5180PinsAreChecked(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.EnsureBoxSettings(removalSettings("", false)); err != nil {
		t.Fatal(err)
	}
	base, _, err := db.LoadBoxSettings() // with the defaults filled in
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	for name, change := range map[string]func(*store.BoxSettings){
		"spi pin":   func(s *store.BoxSettings) { s.RFID.BusyPin = 9 },
		"same pin":  func(s *store.BoxSettings) { s.RFID.BusyPin, s.RFID.ResetPin = 24, 24 },
		"off range": func(s *store.BoxSettings) { s.RFID.ResetPin = 40 },
		"mupihat":   func(s *store.BoxSettings) { s.MuPiHAT.Enabled, s.RFID.BusyPin = true, 17 },
	} {
		check := base
		check.RFID.SelectedReaderType = string(rfid.ReaderTypePN5180SPI)
		change(&check)
		if err := store.ValidateBoxSettings(check); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	check := base
	check.RFID.SelectedReaderType = string(rfid.ReaderTypePN5180SPI)
	if err := store.ValidateBoxSettings(check); err != nil {
		t.Fatalf("default wiring rejected: %v", err)
	}
	if _, err := a.StartRFIDReaderWithType(rfid.ReaderTypePN5180SPI, "/dev/spidev9.9", "x"); err == nil {
		t.Fatal("a foreign device path was opened")
	}
}
