package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestRFIDCandidatesEndpointIncludesPN532Serial(t *testing.T) {
	sysfsRoot := t.TempDir()
	root := t.TempDir()
	devRoot := filepath.Join(root, "dev")
	byIDRoot := filepath.Join(devRoot, "serial", "by-id")
	if err := os.MkdirAll(byIDRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devRoot, "ttyUSB0"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../ttyUSB0", filepath.Join(byIDRoot, "usb-1a86_USB_Serial_CH340_PN532-if00-port0")); err != nil {
		t.Fatal(err)
	}
	a := &API{RFIDSysfsRoot: sysfsRoot, RFIDSerialByIDRoot: byIDRoot, RFIDDevRoot: devRoot}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/candidates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct{ Candidates []rfid.CandidateReader }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Candidates) != 1 || resp.Candidates[0].ReaderType != rfid.ReaderTypePN532UART {
		t.Fatalf("unexpected candidates: %#v", resp.Candidates)
	}
}

func TestRFIDReaderEndpointConnectsPN532UART(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	var openedPath string
	a := &API{Store: db}
	a.PN532ReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		openedPath = devicePath
		f := newFakeReader(readerID, devicePath)
		f.info.Type = rfid.ReaderTypePN532UART
		f.info.Name = name
		return f, nil
	}
	defer a.StopRFIDReader()
	body := "{\"device_path\":\"/dev/ttyUSB0\",\"name\":\"PN532 USB\",\"reader_type\":\"pn532-uart\"}"
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if openedPath != "/dev/ttyUSB0" {
		t.Fatalf("PN532 factory opened %q", openedPath)
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: ok=%v err=%v", ok, err)
	}
	if saved.RFID.SelectedReaderType != string(rfid.ReaderTypePN532UART) || saved.RFID.SelectedReaderDevicePath != "/dev/ttyUSB0" {
		t.Fatalf("PN532 selection not persisted: %#v", saved.RFID)
	}
	if !saved.RFID.SelectedReaderIdentity.Empty() {
		t.Fatalf("PN532 must not keep an evdev identity: %#v", saved.RFID.SelectedReaderIdentity)
	}
}

func TestRFIDReaderEndpointRejectsUnsafePN532Path(t *testing.T) {
	a := &API{}
	body := "{\"device_path\":\"/etc/passwd\",\"name\":\"PN532\",\"reader_type\":\"pn532-uart\"}"
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

// Failed PN532 handshakes must identify the attempted type/path in the Admin
// status, rather than showing an unrelated old HID reader from saved settings.
func TestPN532FailedConnectShowsAttemptAndClearsAfterRecovery(t *testing.T) {
	a := &API{}
	a.PN532ReaderFactory = func(id, path, name string, debounceMS int) (rfid.Reader, error) {
		return nil, errors.New("pn532: waiting for ACK: serial timeout")
	}
	_, err := a.StartRFIDReaderWithType(rfid.ReaderTypePN532UART, "/dev/ttyUSB0", "FT232R")
	if err == nil {
		t.Fatal("expected simulated handshake failure")
	}
	failed := a.rfidStatus()
	if failed.Reader != nil || failed.AttemptedReader == nil {
		t.Fatalf("failed connection should expose only the attempted reader: %+v", failed)
	}
	if failed.AttemptedReader.Type != rfid.ReaderTypePN532UART ||
		failed.AttemptedReader.DevicePath != "/dev/ttyUSB0" ||
		failed.AttemptedReader.Status != rfid.ReaderStatusDisconnected ||
		failed.LastError == "" {
		t.Fatalf("invalid failed-connection diagnostics: %+v", failed)
	}
	a.PN532ReaderFactory = func(id, path, name string, debounceMS int) (rfid.Reader, error) {
		fake := newFakeReader(id, path)
		fake.info.Type = rfid.ReaderTypePN532UART
		return fake, nil
	}
	if _, err := a.StartRFIDReaderWithType(rfid.ReaderTypePN532UART, "/dev/ttyUSB0", "FT232R"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()
	recovered := a.rfidStatus()
	if recovered.Reader == nil || recovered.AttemptedReader != nil || recovered.LastError != "" {
		t.Fatalf("successful reconnect should clear failed attempt: %+v", recovered)
	}
}
