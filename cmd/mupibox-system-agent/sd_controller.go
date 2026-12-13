package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	sdControllerBegin   = "# BEGIN MUPIBOX-NG SD CONTROLLER"
	sdControllerEnd     = "# END MUPIBOX-NG SD CONTROLLER"
	sdControllerDisable = "dtparam=sd=off"
)

type sdControllerStatus struct {
	BootID     string `json:"boot_id,omitempty"`
	Supported  bool   `json:"supported"`
	USBRoot    bool   `json:"usb_root"`
	USBBoot    bool   `json:"usb_boot"`
	CanDisable bool   `json:"can_disable"`
	Disabled   bool   `json:"disabled"`
	Managed    bool   `json:"managed"`
	CanRestore bool   `json:"can_restore"`
	BootSource string `json:"boot_source,omitempty"`
	RootSource string `json:"root_source,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

var sdUSBPartitionPattern = regexp.MustCompile(`^/dev/(sd[a-z]+)[0-9]+$`)

// A USB-root filesystem alone is insufficient: the kernel and config.txt
// partition must ALSO reside on a USB disk. This rules out hybrid SD boot,
// USB root, eMMC and NVMe installations. Never trust the browser for this.
func sdUSBMounts(mounts, sysBlockRoot string) (root, boot string, usbRoot, usbBoot bool) {
	scanner := bufio.NewScanner(strings.NewReader(mounts))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		switch fields[1] {
		case "/":
			root = fields[0]
		case "/boot/firmware":
			boot = fields[0]
		case "/boot":
			if boot == "" {
				boot = fields[0]
			}
		}
	}
	// DietPi mounts the USB root partition as /dev/root. Resolve it using
	// the existing, tested bootloader sysfs helper; never assume /dev/root
	// means USB without checking its physical parent bus below.
	if root == "/dev/root" {
		resolved := filepath.Base(rootBlockDevicePath())
		if sdUSBPartitionPattern.MatchString("/dev/" + resolved) {
			root = "/dev/" + resolved
		}
	}
	resolve := func(source string) (string, bool) {
		match := sdUSBPartitionPattern.FindStringSubmatch(source)
		if match == nil {
			return "", false
		}
		sysPath, err := filepath.EvalSymlinks(filepath.Join(sysBlockRoot, match[1], "device"))
		return match[1], err == nil && strings.Contains(sysPath, string(filepath.Separator)+"usb")
	}
	rootDisk, ru := resolve(root)
	bootDisk, bu := resolve(boot)
	return root, boot, ru, bu && ru && bootDisk == rootDisk
}

func sdControllerSupported(model string) bool {
	if strings.Contains(model, "Compute Module") {
		return false
	}
	return strings.HasPrefix(model, "Raspberry Pi 3 ") ||
		strings.HasPrefix(model, "Raspberry Pi 4 ") ||
		strings.HasPrefix(model, "Raspberry Pi 5 ") ||
		strings.HasPrefix(model, "Raspberry Pi 400 ")
}

// SD=off disables Linux's SD controller (and may disable eMMC on CM boards).
// It does NOT rewrite the EEPROM boot order or promise measurable time saved.
func readSDControllerConfig(raw []byte) (disabled, managed, conflict bool) {
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	starts, ends := 0, 0
	begin, end := -1, -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == sdControllerBegin {
			starts++
			begin = i
		}
		if line == sdControllerEnd {
			ends++
			end = i
		}
	}
	if starts != ends || starts > 1 || ends > 1 {
		return false, false, true
	}
	if starts == 1 {
		// Must match exactly the block authored by this service.
		if end != begin+3 || strings.TrimSpace(lines[begin+1]) != "[all]" ||
			strings.TrimSpace(lines[begin+2]) != sdControllerDisable {
			return false, false, true
		}
		managed = true
	}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		if line == "dtparam=sd=off" {
			disabled = true
			if !managed || i != begin+2 { // external matching directives are never mutated
				if managed {
					conflict = true
				}
			}
		} else if strings.HasPrefix(line, "dtparam=sd=") {
			conflict = true
		}
	}
	return
}

func checkSDControllerStatus(model, root, boot string, usbRoot, usbBoot bool, path string, config []byte) sdControllerStatus {
	disabled, managed, conflict := readSDControllerConfig(config)
	status := sdControllerStatus{
		Supported: sdControllerSupported(model), USBRoot: usbRoot, USBBoot: usbBoot,
		Disabled: disabled, Managed: managed, CanRestore: managed && !conflict,
		RootSource: root, BootSource: boot, ConfigPath: path,
	}
	switch {
	case !status.Supported:
		status.Reason = "SD controller option is only supported for ordinary Raspberry Pi 3, 4 and 5 boards"
	case !usbRoot || !usbBoot:
		status.Reason = "Root and firmware boot partitions must both be on the same USB disk"
	case path == "":
		status.Reason = "boot config not available"
	case conflict:
		status.Reason = "Conflicting or modified SD controller directives in config.txt"
	}
	status.CanDisable = status.Reason == "" && !disabled
	return status
}

func sdControllerBootConfigPath() string {
	for _, p := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func hostSDControllerStatus() (sdControllerStatus, error) {
	modelRaw, err := os.ReadFile("/proc/device-tree/model")
	if err != nil {
		return sdControllerStatus{}, err
	}
	mounts, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return sdControllerStatus{}, err
	}
	root, boot, usbRoot, usbBoot := sdUSBMounts(string(mounts), "/sys/class/block")
	path := sdControllerBootConfigPath()
	var config []byte
	if path != "" {
		config, err = os.ReadFile(path)
		if err != nil {
			return sdControllerStatus{}, err
		}
	}
	status := checkSDControllerStatus(strings.Trim(string(modelRaw), "\x00 \n\r"), root, boot, usbRoot, usbBoot, path, config)
	// An edit's reboot warning is only valid for its starting boot session.
	if bootID, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		status.BootID = strings.TrimSpace(string(bootID))
	}
	return status, nil
}

// This deliberately owns only a small, strict block. Manual and other-tool
// directives are never removed or rewritten.
func changeSDControllerConfig(path string, disable bool) (bool, error) {
	before, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	disabled, managed, conflict := readSDControllerConfig(before)
	if conflict {
		return false, errors.New("conflicting SD controller config; refusing to change boot configuration")
	}
	if disable {
		if disabled {
			return false, nil
		}
		// Preserve existing sd_poll_once and all other unrelated firmware options.
		value := strings.TrimRight(string(before), "\n") + "\n" + sdControllerBegin + "\n[all]\n" + sdControllerDisable + "\n" + sdControllerEnd + "\n"
		return writeFanPWMConfig(path, before, value)
	}
	if !managed {
		return false, nil
	}
	lines := strings.Split(strings.TrimSuffix(string(before), "\n"), "\n")
	start, end := -1, -1
	for i, line := range lines {
		if strings.TrimSpace(line) == sdControllerBegin {
			start = i
		}
		if strings.TrimSpace(line) == sdControllerEnd {
			end = i
		}
	}
	if start < 0 || end != start+3 {
		return false, errors.New("SD controller block differs from MuPiBox-generated content")
	}
	result := append(append([]string{}, lines[:start]...), lines[end+1:]...)
	return writeFanPWMConfig(path, before, strings.Join(result, "\n")+"\n")
}

func setSDControllerDisabled(disable bool) (sdControllerStatus, bool, error) {
	status, err := hostSDControllerStatus()
	if err != nil {
		return sdControllerStatus{}, false, err
	}
	if disable && !status.CanDisable {
		return status, false, fmt.Errorf("SD controller cannot be disabled: %s", status.Reason)
	}
	if !disable && !status.CanRestore {
		return status, false, errors.New("SD controller is not managed by MuPiBox or has conflicting directives")
	}
	changed, err := changeSDControllerConfig(status.ConfigPath, disable)
	if err != nil {
		return status, false, err
	}
	updated, err := hostSDControllerStatus()
	return updated, changed, err
}
