package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSDControllerUSBVerification(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sda")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	usb := filepath.Join(root, "devices", "usb2", "2-2", "target0")
	if err := os.MkdirAll(usb, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(usb, filepath.Join(dir, "device")); err != nil {
		t.Fatal(err)
	}
	mounts := "/dev/sda2 / ext4 rw 0 0\n/dev/sda1 /boot/firmware vfat rw 0 0\n"
	_, _, a, b := sdUSBMounts(mounts, root)
	if !a || !b {
		t.Fatal("same USB disk root and boot must be accepted")
	}
	cases := []struct{ name, contents string }{
		{"SD firmware partition", "/dev/sda2 / ext4 rw 0 0\n/dev/mmcblk0p1 /boot/firmware vfat rw 0 0\n"},
		{"other USB drive", "/dev/sda2 / ext4 rw 0 0\n/dev/sdb1 /boot/firmware vfat rw 0 0\n"},
		{"SD root", "/dev/mmcblk0p2 / ext4 rw 0 0\n/dev/sda1 /boot/firmware vfat rw 0 0\n"},
		{"unrecognized root", "overlay / overlay rw 0 0\n/dev/sda1 /boot/firmware vfat rw 0 0\n"},
		{"missing boot", "/dev/sda2 / ext4 rw 0 0\n"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, _, rootOK, bootOK := sdUSBMounts(tt.contents, root)
			if bootOK {
				t.Fatal("only matching, explicitly verified USB disks are safe")
			}
			if tt.name == "SD root" && rootOK {
				t.Fatal("SD root must be blocked")
			}
		})
	}
	other := filepath.Join(root, "sdc")
	if err := os.MkdirAll(other, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "devices", "mmc0"), filepath.Join(other, "device")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "devices", "mmc0"), 0755); err != nil {
		t.Fatal(err)
	}
	_, _, a, b = sdUSBMounts("/dev/sdc2 / ext4 rw 0 0\n/dev/sdc1 /boot/firmware vfat rw 0 0\n", root)
	if a || b {
		t.Fatal("sd-named non-USB device cannot bypass sysfs bus check")
	}
}

func TestSDControllerDietPiDevRootUsesRealUSBDevice(t *testing.T) {
	old := rootBlockDevicePath
	rootBlockDevicePath = func() string {
		return "../../devices/platform/scb/usb2/host0/block/sda/sda2"
	}
	t.Cleanup(func() { rootBlockDevicePath = old })
	dir := t.TempDir()
	usb := filepath.Join(dir, "devices", "usb2", "2-2")
	if err := os.MkdirAll(usb, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sda"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(usb, filepath.Join(dir, "sda", "device")); err != nil {
		t.Fatal(err)
	}
	root, boot, usbRoot, usbBoot := sdUSBMounts("/dev/root / ext4 rw 0 0\n/dev/sda1 /boot/firmware vfat rw 0 0\n", dir)
	if root != "/dev/sda2" || boot != "/dev/sda1" || !usbRoot || !usbBoot {
		t.Fatalf("DietPi USB root must be recognized: root=%q boot=%q usbRoot=%t usbBoot=%t", root, boot, usbRoot, usbBoot)
	}
	rootBlockDevicePath = func() string { return "../../devices/platform/mmc/block/mmcblk0/mmcblk0p2" }
	_, _, usbRoot, usbBoot = sdUSBMounts("/dev/root / ext4 rw 0 0\n/dev/sda1 /boot/firmware vfat rw 0 0\n", dir)
	if usbRoot || usbBoot {
		t.Fatal("DietPi /dev/root must not assume USB when the real root is SD")
	}
}

func TestSDControllerConfigDisableRestore(t *testing.T) {
	original := "# Extra settings\n[pi4]\ndtparam=sd_poll_once\n[all]\ndtoverlay=vc4-kms-v3d\n"
	p := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(p, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	changed, err := changeSDControllerConfig(p, true)
	if err != nil || !changed {
		t.Fatalf("enable sd=off: %v %v", changed, err)
	}
	updated, _ := os.ReadFile(p)
	for _, value := range []string{original, sdControllerBegin, "[all]\n" + sdControllerDisable, sdControllerEnd} {
		if !strings.Contains(string(updated), value) {
			t.Fatalf("lost %q in %q", value, updated)
		}
	}
	if disabled, managed, conflict := readSDControllerConfig(updated); !disabled || !managed || conflict {
		t.Fatal("managed SD-disabled state not detected")
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatal("changed boot file permissions")
	}
	changed, err = changeSDControllerConfig(p, true)
	if err != nil || changed {
		t.Fatalf("repeat disable should be idempotent: %v %v", changed, err)
	}
	changed, err = changeSDControllerConfig(p, false)
	if err != nil || !changed {
		t.Fatalf("restore: %v %v", changed, err)
	}
	restored, _ := os.ReadFile(p)
	if string(restored) != original {
		t.Fatalf("restore not byte-identical: %q", restored)
	}
	changed, err = changeSDControllerConfig(p, false)
	if err != nil || changed {
		t.Fatal("repeat restore must be no-op")
	}
}

func TestSDControllerNeverTouchesForeignOrBrokenBlocks(t *testing.T) {
	cases := []struct {
		name, input                 string
		blockWrite, alreadyDisabled bool
	}{
		{"external off", "dtparam=sd=off\n", false, true},
		{"external on", "dtparam=sd=on\n", true, false},
		{"broken managed", sdControllerBegin + "\n" + sdControllerDisable + "\n" + sdControllerEnd + "\n", true, false},
		{"duplicate managed", sdControllerBegin + "\n[all]\n" + sdControllerDisable + "\n" + sdControllerEnd + "\n" + sdControllerBegin + "\n[all]\n" + sdControllerDisable + "\n" + sdControllerEnd + "\n", true, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.txt")
			os.WriteFile(p, []byte(tt.input), 0644)
			changed, err := changeSDControllerConfig(p, true)
			if tt.blockWrite && (err == nil || changed) {
				t.Fatalf("unsafe write succeeded: %v %v", changed, err)
			}
			if tt.alreadyDisabled && (changed || err != nil) {
				t.Fatalf("external disable not respected: %v %v", changed, err)
			}
			changed, err = changeSDControllerConfig(p, false)
			if tt.blockWrite && (err == nil || changed) {
				t.Fatalf("unsafe removal succeeded: %v %v", changed, err)
			}
			if tt.alreadyDisabled && (changed || err != nil) {
				t.Fatalf("external disable must not be removed: %v %v", changed, err)
			}
			after, _ := os.ReadFile(p)
			if string(after) != tt.input {
				t.Fatal("modified existing boot config")
			}
		})
	}
}

func TestSDControllerGateRequiresRealUSBAndSupportedBoard(t *testing.T) {
	base := checkSDControllerStatus("Raspberry Pi 4 Model B Rev 1.5", "/dev/sda2", "/dev/sda1", true, true, "/boot/firmware/config.txt", []byte("dtparam=sd_poll_once\n"))
	if !base.CanDisable || base.Disabled || base.CanRestore {
		t.Fatalf("USB-only Pi4 should allow opt-in: %+v", base)
	}
	for _, model := range []string{"Raspberry Pi Compute Module 4 Rev 1.0", "Raspberry Pi Compute Module 5 Rev 1.0", "Generic Linux board"} {
		st := checkSDControllerStatus(model, "/dev/sda2", "/dev/sda1", true, true, "/boot/firmware/config.txt", nil)
		if st.CanDisable || st.Supported {
			t.Errorf("unsafe model %q accepted: %+v", model, st)
		}
	}
	for _, safe := range []struct{ root, boot bool }{{false, true}, {true, false}, {false, false}} {
		st := checkSDControllerStatus("Raspberry Pi 4 Model B Rev 1.5", "/dev/sda2", "/dev/mmcblk0p1", safe.root, safe.boot, "/boot/firmware/config.txt", nil)
		if st.CanDisable {
			t.Fatal("controller disabled with SD boot or root")
		}
	}
	ext := checkSDControllerStatus("Raspberry Pi 4 Model B Rev 1.5", "/dev/sda2", "/dev/sda1", true, true, "/boot/firmware/config.txt", []byte("dtparam=sd=off\n"))
	if !ext.Disabled || ext.CanRestore || ext.CanDisable {
		t.Fatalf("externally managed disabled state must remain read-only: %+v", ext)
	}
}
