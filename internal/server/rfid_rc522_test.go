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

func TestRFIDCandidatesEndpointIncludesRC522SPI(t *testing.T) {
	devRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(devRoot, "spidev0.0"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a := &API{RFIDSysfsRoot: t.TempDir(), RFIDSerialByIDRoot: t.TempDir(), RFIDDevRoot: devRoot}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/candidates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d: %s", w.Code, w.Body.String())
	}
	var resp struct{ Candidates []rfid.CandidateReader }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	// Each SPI node is offered for every SPI reader; nothing probes the bus.
	if len(resp.Candidates) != 3 {
		t.Fatalf("expected RC522, PN532 and PN5180 on SPI0, got %#v", resp.Candidates)
	}
	foundRC522, foundPN532 := false, false
	for _, c := range resp.Candidates {
		if c.DevicePath != "/dev/spidev0.0" {
			t.Fatalf("unexpected device: %#v", c)
		}
		if c.ReaderType == rfid.ReaderTypeRC522SPI {
			foundRC522 = true
		}
		if c.ReaderType == rfid.ReaderTypePN532SPI {
			foundPN532 = true
		}
	}
	if !foundRC522 || !foundPN532 {
		t.Fatalf("missing reader family: %#v", resp.Candidates)
	}
}

func TestRFIDReaderEndpointConnectsRC522SPIAndRestores(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	opens := 0
	a := &API{Store: db}
	a.RC522ReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		opens++
		f := newFakeReader(readerID, devicePath)
		f.info.Type = rfid.ReaderTypeRC522SPI
		f.info.Name = name
		return f, nil
	}
	defer a.StopRFIDReader()
	body := `{"device_path":"/dev/spidev0.0","name":"RC522 SPI","reader_type":"rc522-spi"}`
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", body)
	if w.Code != http.StatusOK {
		t.Fatalf("connect status=%d body=%s", w.Code, w.Body.String())
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: %v %v", ok, err)
	}
	if saved.RFID.SelectedReaderType != "rc522-spi" || saved.RFID.SelectedReaderDevicePath != "/dev/spidev0.0" {
		t.Fatalf("selection not persisted: %#v", saved.RFID)
	}
	if !saved.RFID.SelectedReaderIdentity.Empty() {
		t.Fatalf("SPI reader must not retain USB identity: %#v", saved.RFID.SelectedReaderIdentity)
	}
	// A normal restart restores the configured SPI device without USB identity resolution.
	a.StopRFIDReader()
	if _, err := a.StartRFIDReaderFromSettings(saved.RFID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if opens != 2 {
		t.Fatalf("expected two opens, got %d", opens)
	}
}

func TestRFIDReaderEndpointRejectsUnsafeRC522Path(t *testing.T) {
	a := &API{}
	for _, path := range []string{"/etc/passwd", "/dev/spidev1.0", "/dev/spidev0.0/../../passwd", "/dev/spidev0.2"} {
		body, err := json.Marshal(map[string]any{"device_path": path, "reader_type": "rc522-spi"})
		if err != nil {
			t.Fatal(err)
		}
		w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", string(body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("path=%q status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
}
