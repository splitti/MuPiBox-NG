package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestGPIOInventoryIncludesModernControlsAndChipSelect(t *testing.T) {
	s := store.BoxSettings{}
	s.Buttons.Enabled = true
	s.Buttons.OutputSwitch = store.GPIOButtonPin{Pin: 9}
	s.Rotary.Enabled = true
	s.Rotary.ClockPin = 22
	s.Rotary.DataPin = 23
	s.Rotary.PressPin = 24
	s.Rotary.PressAction = "play_pause"
	s.RFID.Enabled = true
	s.RFID.SelectedReaderType = "rc522-spi"
	s.RFID.SelectedReaderDevicePath = "/dev/spidev0.1"
	inv := buildGPIOInventory(s, "dtparam=spi=on\n", "/boot/firmware/config.txt")
	if !inv.SPIEnabled {
		t.Fatal("SPI boot setting not reported")
	}
	for _, pin := range []int{7, 10, 11, 24} {
		if got := pinStatus(inv, pin); got != "used" {
			t.Errorf("BCM%d should be used, got %q", pin, got)
		}
	}
	if got := pinStatus(inv, 9); got != "conflict" {
		t.Fatalf("RC522 SPI0 conflicts with output-switch button on BCM9, got %q", got)
	}
	if got := pinStatus(inv, 8); got != "free" {
		t.Fatalf("CE0 should be free when RC522 uses CE1, got %q", got)
	}
	if len(inv.Conflicts) != 1 || inv.Conflicts[0] != 9 {
		t.Fatalf("unexpected conflicts: %v", inv.Conflicts)
	}
}

func TestGPIOInventoryEndpointReturnsReadOnlySnapshot(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	handler := api.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/gpio/inventory", nil)
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET inventory: %d: %s", resp.Code, resp.Body.String())
	}
	var inventory gpioInventory
	if err := json.Unmarshal(resp.Body.Bytes(), &inventory); err != nil {
		t.Fatal(err)
	}
	if len(inventory.Pins) != 26 || !strings.Contains(inventory.Note, "cannot detect") {
		t.Fatalf("unexpected inventory payload: %+v", inventory)
	}
	// This endpoint must not expose any write or reset operation.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, "/api/admin/gpio/inventory", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s inventory accepted as status %d", method, rec.Code)
		}
	}
}

func TestRC522SavedStartupRejectsForeignSPIPaths(t *testing.T) {
	api := &API{}
	for _, name := range []string{"/etc/shadow", "/dev/spidev1.0", "/dev/spidev0.0/../other", "/dev/spidev0.2"} {
		_, err := api.StartRFIDReaderFromSettings(store.RFIDSettings{
			SelectedReaderType: "rc522-spi", SelectedReaderDevicePath: name,
		})
		if err == nil || !strings.Contains(err.Error(), "rc522-spi must use /dev/spidev0.0") {
			t.Fatalf("unsafe saved path %q not rejected: %v", name, err)
		}
	}
}
