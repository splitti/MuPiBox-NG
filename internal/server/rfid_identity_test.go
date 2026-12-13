package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func writeRFIDSysfsDevice(t *testing.T, sysfsRoot, event, name, vendor, product string) {
	t.Helper()
	idDir := filepath.Join(sysfsRoot, event, "device", "id")
	if err := os.MkdirAll(idDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysfsRoot, event, "device", "name"), []byte(name+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(idDir, "vendor"), []byte(vendor+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(idDir, "product"), []byte(product+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

const testReaderName = "HXGCoLtd Keyboard"

func testReaderIdentity() store.RFIDReaderIdentity {
	return store.RFIDReaderIdentity{Name: testReaderName, Vendor: "16c0", Product: "27db"}
}

func rfidIdentityTestAPI(t *testing.T) (*API, string) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	sysfsRoot := t.TempDir()
	a := &API{Store: db, RFIDSysfsRoot: sysfsRoot, RFIDByIDRoot: filepath.Join(t.TempDir(), "by-id")}
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		return newFakeReader(readerID, devicePath), nil
	}
	return a, sysfsRoot
}

// TestStartRFIDReaderFromSettingsReconnectsAfterRenumbering is "event
// number changes, same physical reader -> reconnect succeeds" end to end
// through the server layer.
func TestStartRFIDReaderFromSettingsReconnectsAfterRenumbering(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	writeRFIDSysfsDevice(t, sysfsRoot, "event0", testReaderName, "16c0", "27db")

	info, err := a.StartRFIDReaderFromSettings(store.RFIDSettings{
		Enabled: true, SelectedReaderName: testReaderName, SelectedReaderIdentity: testReaderIdentity(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.DevicePath != "/dev/input/event0" {
		t.Fatalf("expected to reconnect at the reader's new event number, got %q", info.DevicePath)
	}
}

// TestStartRFIDReaderFromSettingsNeverOpensTouchscreenAtOldNumber is "old
// event number now belongs to touchscreen -> must NOT open touchscreen".
func TestStartRFIDReaderFromSettingsNeverOpensTouchscreenAtOldNumber(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	writeRFIDSysfsDevice(t, sysfsRoot, "event4", "10-0038 generic ft5x06 (00)", "", "")
	writeRFIDSysfsDevice(t, sysfsRoot, "event0", testReaderName, "16c0", "27db")

	info, err := a.StartRFIDReaderFromSettings(store.RFIDSettings{
		Enabled: true, SelectedReaderDevicePath: "/dev/input/event4", // stale, pre-migration value
		SelectedReaderName: testReaderName, SelectedReaderIdentity: testReaderIdentity(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.DevicePath == "/dev/input/event4" {
		t.Fatal("must never open the touchscreen just because it now sits at the old event path")
	}
	if info.DevicePath != "/dev/input/event0" {
		t.Fatalf("expected the reader's real, current path, got %q", info.DevicePath)
	}
}

// TestStartRFIDReaderFromSettingsReturnsNotPresentWhenReaderAbsent is
// "reader temporarily absent -> clear status, no crash".
func TestStartRFIDReaderFromSettingsReturnsNotPresentWhenReaderAbsent(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	writeRFIDSysfsDevice(t, sysfsRoot, "event2", "10-0038 generic ft5x06 (00)", "", "")

	_, err := a.StartRFIDReaderFromSettings(store.RFIDSettings{
		Enabled: true, SelectedReaderName: testReaderName, SelectedReaderIdentity: testReaderIdentity(),
	})
	if !errors.Is(err, errRFIDReaderNotPresent) {
		t.Fatalf("expected errRFIDReaderNotPresent, got %v", err)
	}
	status := a.rfidStatus()
	if status.Reader != nil {
		t.Fatalf("expected no active reader, got %#v", status.Reader)
	}
	if status.LastError != "" {
		t.Fatalf("an absent reader must not surface as a status error, got %q", status.LastError)
	}
}

// TestStartRFIDReaderFromSettingsAutoReconnectsWithNewEventNumber is
// "reader returns with new event number -> auto-reconnect": absent at
// first startup attempt, present later with a different number.
func TestStartRFIDReaderFromSettingsAutoReconnectsWithNewEventNumber(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	settings := store.RFIDSettings{Enabled: true, SelectedReaderName: testReaderName, SelectedReaderIdentity: testReaderIdentity()}

	if _, err := a.StartRFIDReaderFromSettings(settings); !errors.Is(err, errRFIDReaderNotPresent) {
		t.Fatalf("expected not-present on the first attempt, got %v", err)
	}

	// The reader is plugged in later, and lands on a number that was never
	// used before.
	writeRFIDSysfsDevice(t, sysfsRoot, "event9", testReaderName, "16c0", "27db")
	info, err := a.StartRFIDReaderFromSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if info.DevicePath != "/dev/input/event9" {
		t.Fatalf("expected auto-reconnect at the new event number, got %q", info.DevicePath)
	}
}

// TestStartRFIDReaderFromSettingsAmbiguousWithTwoMatches is "multiple
// matching devices -> deterministic/error state".
func TestStartRFIDReaderFromSettingsAmbiguousWithTwoMatches(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	writeRFIDSysfsDevice(t, sysfsRoot, "event0", testReaderName, "16c0", "27db")
	writeRFIDSysfsDevice(t, sysfsRoot, "event1", testReaderName, "16c0", "27db")

	_, err := a.StartRFIDReaderFromSettings(store.RFIDSettings{
		Enabled: true, SelectedReaderName: testReaderName, SelectedReaderIdentity: testReaderIdentity(),
	})
	if !errors.Is(err, rfid.ErrAmbiguousReader) {
		t.Fatalf("expected rfid.ErrAmbiguousReader, got %v", err)
	}
	status := a.rfidStatus()
	if status.LastError == "" {
		t.Fatal("expected the ambiguous outcome to be surfaced in the status endpoint")
	}
}

// TestStartRFIDReaderFromSettingsMigratesLegacyDevicePathAndPersistsIdentity
// covers "bestehende gespeicherte eventN-Konfiguration möglichst
// migrieren/fallbacken": a pre-existing configuration with no stored
// identity at all falls back to its raw device_path once, and a proper
// identity is persisted afterwards so every later boot uses the robust
// path instead.
func TestStartRFIDReaderFromSettingsMigratesLegacyDevicePathAndPersistsIdentity(t *testing.T) {
	a, sysfsRoot := rfidIdentityTestAPI(t)
	writeRFIDSysfsDevice(t, sysfsRoot, "event4", testReaderName, "16c0", "27db")

	info, err := a.StartRFIDReaderFromSettings(store.RFIDSettings{
		Enabled: true, SelectedReaderDevicePath: "/dev/input/event4", SelectedReaderName: testReaderName,
		// SelectedReaderIdentity intentionally left empty: pre-existing config.
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.DevicePath != "/dev/input/event4" {
		t.Fatalf("expected the one-time fallback to open the stored path, got %q", info.DevicePath)
	}
	saved, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("expected settings to load, ok=%v err=%v", ok, err)
	}
	if saved.RFID.SelectedReaderIdentity.Empty() {
		t.Fatal("expected a proper identity to be persisted after the migration fallback succeeded")
	}
	if saved.RFID.SelectedReaderIdentity.Name != testReaderName {
		t.Fatalf("unexpected persisted identity: %#v", saved.RFID.SelectedReaderIdentity)
	}
}
