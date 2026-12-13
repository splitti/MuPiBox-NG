package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const sdOverclockKey = "dtparam=sd_overclock="

// validSDOverclockMHz lists the accepted values: 0 removes the override
// (kernel default, 50 MHz for DDR50/high-speed), 75 and 100 raise the clock the
// MMC framework uses when it requests 50 MHz. This is outside the SD card
// specification and only affects the microSD slot, never USB storage.
func validSDOverclockMHz(mhz int) bool {
	return mhz == 0 || mhz == 75 || mhz == 100
}

// firstOverlayOrSection returns the index of the first "dtoverlay=" line or
// "[section]" header, or len(lines) when there is none.
func firstOverlayOrSection(lines []string) int {
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "dtoverlay=") || strings.HasPrefix(trimmed, "[") {
			return index
		}
	}
	return len(lines)
}

// applySDOverclockLines returns the boot config lines with the managed
// sd_overclock dtparam set to mhz, or without it when mhz is 0.
//
// The dtparam must stay in the global block BEFORE the first dtoverlay= line:
// the firmware hands dtparam lines that follow a dtoverlay to that overlay, so a
// line appended at the end never reached the base device tree (verified on a
// Pi 4: no brcm,overclock-50 property appeared and the card stayed at 50 MHz).
func applySDOverclockLines(lines []string, mhz int) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, sdOverclockKey) || strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(trimmed, "#")), sdOverclockKey) {
			continue
		}
		kept = append(kept, line)
	}
	if mhz <= 0 {
		return kept
	}
	at := firstOverlayOrSection(kept)
	out := make([]string, 0, len(kept)+1)
	out = append(out, kept[:at]...)
	out = append(out, fmt.Sprintf("%s%d", sdOverclockKey, mhz))
	return append(out, kept[at:]...)
}

func setSDOverclock(path string, mhz int) error {
	if !validSDOverclockMHz(mhz) {
		return errors.New("sd overclock must be 0, 75 or 100 MHz")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	content := strings.Join(applySDOverclockLines(lines, mhz), "\n") + "\n"
	if content == string(raw) {
		return nil
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-config-*")
	if err != nil {
		return fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(content); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write Raspberry Pi boot config: %w", err)
	}
	return os.Rename(temporaryPath, path)
}

func setSDOverclockOnHost(mhz int) error {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return setSDOverclock(path, mhz)
		}
	}
	return errors.New("Raspberry Pi boot config was not found")
}
