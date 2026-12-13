package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/bootconfig"
)

const (
	fanPWMBegin   = "# BEGIN MUPIBOX-NG FAN HARDWARE PWM"
	fanPWMEnd     = "# END MUPIBOX-NG FAN HARDWARE PWM"
	fanPWMOverlay = "dtoverlay=pwm-2chan,pin=12,func=4,pin2=13,func2=4"
)

// No automatic rewrite of unknown firmware settings. The user must explicitly
// request hardware PWM after saving their custom fan/LED GPIO mapping.
func configureFanPWMBlock(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	before := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	start, end := bootconfig.FindBlock(before, fanPWMBegin, fanPWMEnd)
	if strings.Contains(string(raw), fanPWMBegin) && start < 0 {
		return false, errors.New("incomplete MuPiBox PWM marker block")
	}
	if strings.Contains(string(raw), fanPWMEnd) && end < 0 {
		return false, errors.New("incomplete MuPiBox PWM marker block")
	}
	clean := bootconfig.StripBlock(before, fanPWMBegin, fanPWMEnd)
	external := false
	for _, line := range clean {
		trimmed := strings.TrimSpace(line)
		key, ok := bootconfig.Key(trimmed)
		if !ok {
			continue
		}
		if key == "dtoverlay:pwm" || key == "dtoverlay:pwm-2chan" || key == "dtoverlay:pwm-pi5" {
			if trimmed != fanPWMOverlay {
				return false, fmt.Errorf("existing PWM overlay conflicts: %s", trimmed)
			}
			external = true
		}
	}
	if external && start >= 0 {
		return false, errors.New("duplicate external PWM overlay detected")
	}
	if external {
		return false, nil
	}
	// All third-party lines are preserved. A managed block is maintained
	// idempotently, so repeated actions cannot duplicate the overlay.
	after := append([]string{}, clean...)
	after = append(after, fanPWMBegin, fanPWMOverlay, fanPWMEnd)
	if strings.Join(before, "\n") == strings.Join(after, "\n") {
		return false, nil
	}
	return writeFanPWMConfig(path, raw, strings.Join(after, "\n")+"\n")
}

// removeFanPWMBlock removes ONLY the verified MuPiBox-managed block.
// An overlay supplied manually or by another tool is never modified. This
// operation only changes the *next* boot; current PWM output is untouched.
func removeFanPWMBlock(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	before := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	begins, ends := 0, 0
	for _, line := range before {
		if strings.TrimSpace(line) == fanPWMBegin {
			begins++
		}
		if strings.TrimSpace(line) == fanPWMEnd {
			ends++
		}
	}
	if begins == 0 && ends == 0 {
		return false, nil
	}
	if begins != 1 || ends != 1 {
		return false, errors.New("invalid or duplicated MuPiBox PWM marker block; refusing removal")
	}
	start, end := bootconfig.FindBlock(before, fanPWMBegin, fanPWMEnd)
	if start < 0 || end != start+2 || strings.TrimSpace(before[start+1]) != fanPWMOverlay {
		return false, errors.New("MuPiBox PWM block was modified; refusing to delete custom directives")
	}
	after := bootconfig.StripBlock(before, fanPWMBegin, fanPWMEnd)
	return writeFanPWMConfig(path, raw, strings.Join(after, "\n")+"\n")
}

func writeFanPWMConfig(path string, before []byte, updated string) (bool, error) {
	if string(before) == updated {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mupibox-fan-pwm-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(updated); err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}

func removeFanPWMOverlay() (changed bool, path string, err error) {
	for _, candidate := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			changed, err = removeFanPWMBlock(candidate)
			return changed, candidate, err
		}
	}
	return false, "", errors.New("Raspberry Pi boot config not found")
}

func applyFanPWMOverlay(fanPin int) (changed bool, path string, err error) {
	if fanPin != 12 && fanPin != 13 {
		return false, "", errors.New("hardware PWM supports fan GPIO12 or GPIO13 only")
	}
	modelRaw, err := os.ReadFile("/proc/device-tree/model")
	if err != nil {
		return false, "", errors.New("Raspberry Pi board model not found")
	}
	model := strings.Trim(string(modelRaw), "\x00\r\n ")
	if !strings.HasPrefix(model, "Raspberry Pi 3 ") &&
		!strings.HasPrefix(model, "Raspberry Pi 4 ") &&
		!strings.HasPrefix(model, "Raspberry Pi Compute Module 4 ") {
		return false, "", fmt.Errorf("PWM overlay unsupported on this board: %s", model)
	}
	for _, candidate := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			changed, err = configureFanPWMBlock(candidate)
			return changed, candidate, err
		}
	}
	return false, "", errors.New("Raspberry Pi boot config not found")
}
