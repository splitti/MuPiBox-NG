package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestPN532GPIOReadersCandidatesAndPersistence(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"serial0", "ttyAMA0", "spidev0.0"} {
		if err := os.WriteFile(filepath.Join(root, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := &API{RFIDSysfsRoot: t.TempDir(), RFIDSerialByIDRoot: filepath.Join(root, "by-id"), RFIDDevRoot: root}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/candidates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("candidates: %s", w.Body.String())
	}
	var response struct{ Candidates []rfid.CandidateReader }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	found := map[rfid.ReaderType]bool{}
	for _, c := range response.Candidates {
		found[c.ReaderType] = true
	}
	if !found[rfid.ReaderTypePN532SPI] || !found[rfid.ReaderTypePN532GPIOUART] {
		t.Fatalf("missing GPIO readers: %+v", response.Candidates)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a = &API{Store: db}
	opened := map[rfid.ReaderType]int{}
	factory := func(typ rfid.ReaderType) RFIDReaderFactory {
		return func(id, path, name string, debounceMS int) (rfid.Reader, error) {
			opened[typ]++
			r := newFakeReader(id, path)
			r.info.Type = typ
			return r, nil
		}
	}
	a.PN532SPIReaderFactory = factory(rfid.ReaderTypePN532SPI)
	a.PN532GPIOUARTReaderFactory = factory(rfid.ReaderTypePN532GPIOUART)
	defer a.StopRFIDReader()
	for _, tc := range []struct {
		typ  rfid.ReaderType
		path string
	}{
		{rfid.ReaderTypePN532SPI, "/dev/spidev0.0"},
		{rfid.ReaderTypePN532GPIOUART, "/dev/ttyAMA0"},
	} {
		body, _ := json.Marshal(map[string]string{"reader_type": string(tc.typ), "device_path": tc.path, "name": "PN532"})
		w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", string(body))
		if w.Code != http.StatusOK {
			t.Fatalf("%s connect %d: %s", tc.typ, w.Code, w.Body.String())
		}
		settings, ok, err := db.LoadBoxSettings()
		if err != nil || !ok {
			t.Fatalf("load: %v, %v", ok, err)
		}
		if settings.RFID.SelectedReaderType != string(tc.typ) || settings.RFID.SelectedReaderDevicePath != tc.path {
			t.Fatalf("not persisted: %+v", settings.RFID)
		}
		a.StopRFIDReader()
		if _, err := a.StartRFIDReaderFromSettings(settings.RFID); err != nil {
			t.Fatalf("restore: %v", err)
		}
		if opened[tc.typ] != 2 {
			t.Fatalf("restore failed for %s: opens=%d", tc.typ, opened[tc.typ])
		}
	}
}

func TestPN532GPIOReaderRejectsInvalidPaths(t *testing.T) {
	a := &API{}
	for _, tc := range []struct {
		typ  string
		path string
	}{
		{"pn532-spi", "/dev/spidev1.0"},
		{"pn532-spi", "/etc/passwd"},
		{"pn532-gpio-uart", "/dev/ttyAMA10"}, // Pi 5 debug port, not GPIO14/15
		{"pn532-gpio-uart", "/dev/ttyUSB0"},
		{"pn532-gpio-uart", "/dev/ttyAMA0/../console"},
	} {
		body, _ := json.Marshal(map[string]string{"reader_type": tc.typ, "device_path": tc.path})
		w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", string(body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s %s: %d %s", tc.typ, tc.path, w.Code, w.Body.String())
		}
	}
}
func TestPN532GPIOInventoryDetectsConflicts(t *testing.T) {
	s := store.BoxSettings{}
	s.RFID.Enabled = true
	s.RFID.SelectedReaderType = "pn532-gpio-uart"
	s.RFID.SelectedReaderDevicePath = "/dev/ttyAMA0"
	s.Buttons.Enabled = true
	s.Buttons.PlayPause = store.GPIOButtonPin{Pin: 14}
	inv := buildGPIOInventory(s, "", "")
	if pinStatus(inv, 14) != "conflict" || pinStatus(inv, 15) != "used" {
		t.Fatalf("UART assignments: %+v", inv.Conflicts)
	}
	s.Buttons.PlayPause.Pin = 9
	s.RFID.SelectedReaderType = "pn532-spi"
	s.RFID.SelectedReaderDevicePath = "/dev/spidev0.0"
	inv = buildGPIOInventory(s, "dtparam=spi=on", "")
	if pinStatus(inv, 9) != "conflict" || pinStatus(inv, 8) != "used" || !inv.SPIEnabled {
		t.Fatalf("SPI assignments: %+v", inv.Conflicts)
	}
}
