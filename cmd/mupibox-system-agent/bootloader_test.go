package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootloaderStatusHelpers(t *testing.T) {
	restore := rootBlockDevicePath
	rootBlockDevicePath = func() string {
		return "../../devices/platform/scb/fd500000.pcie/usb2/2-2/host0/block/sda/sda2"
	}
	t.Cleanup(func() { rootBlockDevicePath = restore })
	if !hasEEPROMBootloader("raspberrypi,4-model-b brcm,bcm2711") || !hasEEPROMBootloader("raspberrypi,5-model-b brcm,bcm2712") {
		t.Fatal("Pi 4 and Pi 5 have an EEPROM bootloader")
	}
	if hasEEPROMBootloader("raspberrypi,3-model-b brcm,bcm2837") {
		t.Fatal("a Pi 3 has no EEPROM bootloader")
	}
	for mounts, want := range map[string]string{
		"/dev/sda2 / ext4 rw 0 0\n":      "usb",
		"/dev/mmcblk0p2 / ext4 rw 0 0\n": "sd",
		"/dev/nvme0n1p2 / ext4 rw 0 0\n": "nvme",
		"overlay / overlay rw 0 0\n":     "unknown",
		"/dev/sda1 /boot vfat rw 0 0\n":  "unknown",
		"/dev/root / ext4 rw 0 0\n":      "usb",
	} {
		if got := rootBootDevice(mounts); got != want {
			t.Errorf("%q: %s, want %s", mounts, got, want)
		}
	}
	for value, want := range map[string]string{"": "sd-first", "0xf41": "sd-first", "0xF14": "usb-first", "0xf461": "custom"} {
		if got := bootOrderName(value); got != want {
			t.Errorf("BOOT_ORDER=%q: %s, want %s", value, got, want)
		}
	}
	if got := parseBootOrder("[all]\nBOOT_UART=0\nBOOT_ORDER=0xf14\n"); got != "0xf14" {
		t.Fatalf("parseBootOrder: %q", got)
	}
}

func TestWithBootOrderKeepsTheOtherSettings(t *testing.T) {
	config := "[all]\nBOOT_UART=0\nBOOT_ORDER=0xf41\nDISABLE_HDMI=1\n"
	got := withBootOrder(config, bootOrderUSBFirst)
	if got != "[all]\nBOOT_UART=0\nBOOT_ORDER=0xf14\nDISABLE_HDMI=1\n" {
		t.Fatalf("replace: %q", got)
	}
	if got := withBootOrder("[all]\nBOOT_UART=0", bootOrderUSBFirst); got != "[all]\nBOOT_UART=0\nBOOT_ORDER=0xf14\n" {
		t.Fatalf("append: %q", got)
	}
}

// fakeEEPROM points the bootloader helpers at a Pi 4 booting from USB.
func fakeEEPROM(t *testing.T, config string) (applied *[]string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	restore := []func(){}
	set := func(target *string, value string) {
		old := *target
		*target = value
		restore = append(restore, func() { *target = old })
	}
	set(&deviceTreeModel, write("model", "Raspberry Pi 4 Model B Rev 1.1\x00"))
	set(&deviceTreeCompatible, write("compatible", "raspberrypi,4-model-b\x00brcm,bcm2711\x00"))
	set(&procMounts, write("mounts", "/dev/sda2 / ext4 rw 0 0\n"))
	set(&stagedBootOrderFile, filepath.Join(dir, "boot-order-staged"))
	oldDirs, oldRead, oldApply, oldTool := bootPartitionDirs, readEEPROMConfig, applyEEPROMConfig, eepromToolAvailable
	bootPartitionDirs = []string{filepath.Join(dir, "boot")}
	eepromToolAvailable = func() bool { return true }
	readEEPROMConfig = func(context.Context) (string, error) { return config, nil }
	var calls []string
	applyEEPROMConfig = func(_ context.Context, path string) error {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		calls = append(calls, string(raw))
		return nil
	}
	t.Cleanup(func() {
		for _, undo := range restore {
			undo()
		}
		bootPartitionDirs, readEEPROMConfig, applyEEPROMConfig, eepromToolAvailable = oldDirs, oldRead, oldApply, oldTool
	})
	return &calls
}

func TestSetBootOrderStagesOnlyAChange(t *testing.T) {
	applied := fakeEEPROM(t, "[all]\nBOOT_UART=0\nBOOT_ORDER=0xf41\n")
	changed, err := setBootOrder(context.Background(), "sd-first")
	if err != nil || changed || len(*applied) != 0 {
		t.Fatalf("same order: changed=%t err=%v applied=%v", changed, err, *applied)
	}
	changed, err = setBootOrder(context.Background(), "usb-first")
	if err != nil || !changed || len(*applied) != 1 || !strings.Contains((*applied)[0], "BOOT_ORDER=0xf14") || !strings.Contains((*applied)[0], "BOOT_UART=0") {
		t.Fatalf("usb-first: changed=%t err=%v applied=%v", changed, err, *applied)
	}
	if _, err := setBootOrder(context.Background(), "network-first"); err == nil {
		t.Fatal("unknown order accepted")
	}
}

func TestBootloaderStatusOnAPi4BootingFromUSB(t *testing.T) {
	fakeEEPROM(t, "BOOT_ORDER=0xf14\n")
	status := readBootloaderStatus(context.Background())
	if !status.Available || status.Order != "usb-first" || status.BootDevice != "usb" || status.Model != "Raspberry Pi 4 Model B Rev 1.1" || status.Pending {
		t.Fatalf("%+v", status)
	}
}

func TestBootloaderStatusReportsAStagedUpdate(t *testing.T) {
	fakeEEPROM(t, "BOOT_ORDER=0xf41\n")
	if err := os.MkdirAll(bootPartitionDirs[0], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bootPartitionDirs[0], "pieeprom.upd"), []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedBootOrderFile, []byte("usb-first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status := readBootloaderStatus(context.Background())
	if !status.Pending || status.PendingFor != "usb-first" || status.Order != "sd-first" {
		t.Fatalf("%+v", status)
	}
	// Choosing the current order again overrides the staged change.
	changed, err := setBootOrder(context.Background(), "sd-first")
	if err != nil || !changed {
		t.Fatalf("override staged update: changed=%t err=%v", changed, err)
	}
}

func TestSetBootOrderRefusesAnEmptyConfigurationRead(t *testing.T) {
	applied := fakeEEPROM(t, "BOOT_ORDER=0xf41\n")
	readEEPROMConfig = func(context.Context) (string, error) { return "\n", nil }
	if _, err := setBootOrder(context.Background(), "usb-first"); err == nil || len(*applied) != 0 {
		t.Fatalf("staged a configuration from an empty read: err=%v applied=%v", err, *applied)
	}
}

func TestBootloaderStatusOnAPi3(t *testing.T) {
	fakeEEPROM(t, "")
	deviceTreeCompatible = filepath.Join(t.TempDir(), "missing")
	if status := readBootloaderStatus(context.Background()); status.Available || status.Reason != "no-eeprom" {
		t.Fatalf("%+v", status)
	}
	if _, err := setBootOrder(context.Background(), "usb-first"); err == nil {
		t.Fatal("boot order changed on a board without EEPROM")
	}
}
