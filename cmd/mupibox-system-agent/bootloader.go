package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The Raspberry Pi 4/400/CM4 and 5 keep their bootloader, and with it the
// order of boot devices, in an EEPROM. "usb-first" saves 1-2 s on every boot
// from a USB stick or SSD, but makes every boot from an SD card wait for USB
// storage first (up to 20 s without any USB drive), so the admin page shows
// what this box boots from and asks before changing it.
const (
	bootOrderSDFirst  = "0xf41"
	bootOrderUSBFirst = "0xf14"
)

var (
	bootOrderLine     = regexp.MustCompile(`(?m)^BOOT_ORDER=.*$`)
	eepromSettingLine = regexp.MustCompile(`(?m)^[A-Z][A-Z0-9_]*=`)
)

type bootloaderStatus struct {
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
	Model      string `json:"model,omitempty"`
	BootDevice string `json:"boot_device"`           // sd, usb, nvme, unknown
	BootOrder  string `json:"boot_order,omitempty"`  // raw value, e.g. 0xf41
	Order      string `json:"order"`                 // sd-first, usb-first, custom
	Pending    bool   `json:"pending"`               // an EEPROM update waits for the next reboot
	PendingFor string `json:"pending_for,omitempty"` // order staged by this agent
}

// Paths are variables so tests can point them at fixtures.
var (
	deviceTreeModel      = "/proc/device-tree/model"
	deviceTreeCompatible = "/proc/device-tree/compatible"
	procMounts           = "/proc/self/mounts"
	bootPartitionDirs    = []string{"/boot/firmware", "/boot"}
	stagedBootOrderFile  = "/run/mupibox-system-agent/boot-order-staged"
	eepromToolAvailable  = func() bool { _, err := exec.LookPath("rpi-eeprom-config"); return err == nil }
	// rootBlockDevicePath resolves the block device of "/" in sysfs; DietPi
	// mounts it as /dev/root, which says nothing about the bus.
	rootBlockDevicePath = func() string {
		var st unix.Stat_t
		if err := unix.Stat("/", &st); err != nil {
			return ""
		}
		dev := uint64(st.Dev)
		link, err := os.Readlink(fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(dev), unix.Minor(dev)))
		if err != nil {
			return ""
		}
		return link
	}
	readEEPROMConfig = func(ctx context.Context) (string, error) {
		out, err := exec.CommandContext(ctx, "rpi-eeprom-config").Output()
		return string(out), err
	}
	applyEEPROMConfig = func(ctx context.Context, path string) error {
		return runCommand(ctx, "systemd-run", "--quiet", "--wait", "--pipe", "--collect", "rpi-eeprom-config", "--apply", path)
	}
)

func readTrimmed(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " "))
}

// hasEEPROMBootloader: BCM2711 (Pi 4, Pi 400, CM4) and BCM2712 (Pi 5).
func hasEEPROMBootloader(compatible string) bool {
	return strings.Contains(compatible, "brcm,bcm2711") || strings.Contains(compatible, "brcm,bcm2712")
}

// rootBootDevice reports what the root file system lives on.
func rootBootDevice(mounts string) string {
	scanner := bufio.NewScanner(strings.NewReader(mounts))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[1] != "/" {
			continue
		}
		source := fields[0]
		if source == "/dev/root" {
			source = "/dev/" + filepath.Base(rootBlockDevicePath())
		}
		switch {
		case strings.HasPrefix(source, "/dev/mmcblk"):
			return "sd"
		case strings.HasPrefix(source, "/dev/sd"):
			return "usb"
		case strings.HasPrefix(source, "/dev/nvme"):
			return "nvme"
		}
	}
	return "unknown"
}

func parseBootOrder(config string) string {
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "BOOT_ORDER="); ok {
			return strings.ToLower(strings.TrimSpace(value))
		}
	}
	return ""
}

func bootOrderName(value string) string {
	switch strings.ToLower(value) {
	case "", bootOrderSDFirst:
		// An empty BOOT_ORDER means the firmware default, SD first.
		return "sd-first"
	case bootOrderUSBFirst:
		return "usb-first"
	}
	return "custom"
}

func pendingEEPROMUpdate() bool {
	for _, dir := range bootPartitionDirs {
		if _, err := os.Stat(filepath.Join(dir, "pieeprom.upd")); err == nil {
			return true
		}
	}
	return false
}

func readBootloaderStatus(ctx context.Context) bootloaderStatus {
	mounts, _ := os.ReadFile(procMounts)
	status := bootloaderStatus{Model: readTrimmed(deviceTreeModel), BootDevice: rootBootDevice(string(mounts)), Order: "sd-first"}
	if !hasEEPROMBootloader(readTrimmed(deviceTreeCompatible)) {
		status.Reason = "no-eeprom"
		return status
	}
	if !eepromToolAvailable() {
		status.Reason = "rpi-eeprom-missing"
		return status
	}
	config, err := readEEPROMConfig(ctx)
	if err != nil {
		status.Reason = "read-failed"
		return status
	}
	status.Available = true
	status.BootOrder = parseBootOrder(config)
	status.Order = bootOrderName(status.BootOrder)
	status.Pending = pendingEEPROMUpdate()
	if status.Pending {
		status.PendingFor = readTrimmed(stagedBootOrderFile)
	}
	return status
}

func bootloaderStatusJSON(ctx context.Context) (string, error) {
	raw, err := json.Marshal(readBootloaderStatus(ctx))
	return string(raw), err
}

// withBootOrder returns config with BOOT_ORDER set to value, keeping every
// other setting as it is.
func withBootOrder(config, value string) string {
	line := "BOOT_ORDER=" + value
	if bootOrderLine.MatchString(config) {
		return bootOrderLine.ReplaceAllString(config, line)
	}
	if config != "" && !strings.HasSuffix(config, "\n") {
		config += "\n"
	}
	return config + line + "\n"
}

// setBootOrder stages an EEPROM update with the wanted boot order; the
// bootloader writes it during the next reboot. Returns changed=false when the
// EEPROM already has that order.
func setBootOrder(ctx context.Context, order string) (bool, error) {
	value := map[string]string{"sd-first": bootOrderSDFirst, "usb-first": bootOrderUSBFirst}[order]
	if value == "" {
		return false, errors.New("boot order must be sd-first or usb-first")
	}
	status := readBootloaderStatus(ctx)
	if !status.Available {
		return false, fmt.Errorf("bootloader EEPROM is not available on this device (%s)", status.Reason)
	}
	if status.Order == order && !status.Pending {
		return false, nil
	}
	config, err := readEEPROMConfig(ctx)
	if err != nil {
		return false, fmt.Errorf("read bootloader configuration: %w", err)
	}
	// Never stage a configuration built from an empty or garbled read: it
	// would silently drop every other bootloader setting.
	if !eepromSettingLine.MatchString(config) {
		return false, errors.New("could not read the current bootloader configuration")
	}
	staged := filepath.Join(filepath.Dir(stagedBootOrderFile), fmt.Sprintf("boot-order-%d.conf", time.Now().UnixNano()))
	if err := os.WriteFile(staged, []byte(withBootOrder(config, value)), 0o600); err != nil {
		return false, err
	}
	defer os.Remove(staged)
	if err := applyEEPROMConfig(ctx, staged); err != nil {
		return false, fmt.Errorf("stage bootloader update: %w", err)
	}
	_ = os.WriteFile(stagedBootOrderFile, []byte(order+"\n"), 0o644)
	return true, nil
}
