package rfid

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectPN532UARTCandidatesPrefersStableByID(t *testing.T) {
	root := t.TempDir()
	devRoot := filepath.Join(root, "dev")
	byIDRoot := filepath.Join(devRoot, "serial", "by-id")
	if err := os.MkdirAll(byIDRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devRoot, "ttyUSB0"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	name := "usb-1a86_USB_Serial_CH340_ABC123-if00-port0"
	if err := os.Symlink("../../ttyUSB0", filepath.Join(byIDRoot, name)); err != nil {
		t.Fatal(err)
	}

	got := DetectPN532UARTCandidates(byIDRoot, devRoot)
	if len(got) != 1 {
		t.Fatalf("expected one stable candidate, got %#v", got)
	}
	if got[0].DevicePath != "/dev/serial/by-id/"+name {
		t.Fatalf("unexpected device path %q", got[0].DevicePath)
	}
	if got[0].ReaderType != ReaderTypePN532UART || !got[0].Recommended {
		t.Fatalf("expected recommended PN532 UART candidate, got %#v", got[0])
	}
}

func TestDetectPN532UARTCandidatesFallsBackToRawTTY(t *testing.T) {
	root := t.TempDir()
	devRoot := filepath.Join(root, "dev")
	if err := os.MkdirAll(devRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devRoot, "ttyACM2"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	got := DetectPN532UARTCandidates(filepath.Join(root, "missing"), devRoot)
	if len(got) != 1 || got[0].DevicePath != "/dev/ttyACM2" {
		t.Fatalf("unexpected candidates: %#v", got)
	}
}

func TestDetectCandidateReadersIgnoresPowerButton(t *testing.T) {
	root := t.TempDir()
	writeSysfsDeviceFull(t, root, "event0", "soc:shutdown_button@3", "", "", "", "")
	writeSysfsDeviceFull(t, root, "event1", "gpio-keys", "", "", "", "")
	writeSysfsDeviceFull(t, root, "event2", "HXGCoLtd Keyboard", "16c0", "27db", "", "")
	got := DetectCandidateReaders(root)
	if len(got) != 1 || got[0].DevicePath != "/dev/input/event2" {
		t.Fatalf("must exclude power buttons while keeping real USB RFID keyboards: %+v", got)
	}
}
