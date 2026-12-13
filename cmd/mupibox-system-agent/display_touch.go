package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Only the DSI 7inch overlay has a documented, verified 180 degree touch
// inversion on the Waveshare 5 inch panel. Do not mutate other overlays.
// Keep independent flags such as dsi0, noaudio and panel dimensions.
const invertibleDSIOverlay = "dtoverlay=vc4-kms-dsi-7inch"

func touchRotationInBootLines(lines []string) (int, bool) {
	for _, line := range lines {
		value := strings.TrimSpace(line)
		if value != invertibleDSIOverlay && !strings.HasPrefix(value, invertibleDSIOverlay+",") {
			continue
		}
		parts := strings.Split(value, ",")
		x, y := false, false
		for _, part := range parts[1:] {
			if part == "invx" || part == "invx=1" {
				x = true
			}
			if part == "invy" || part == "invy=1" {
				y = true
			}
		}
		if x && y {
			return 180, true
		}
		return 0, true
	}
	return 0, false
}

func setTouchRotationBootLines(lines []string, angle int) ([]string, error) {
	if angle != 0 && angle != 180 {
		return nil, errors.New("touch rotation must be 0 or 180")
	}
	updated := append([]string(nil), lines...)
	matches := 0
	for i, line := range updated {
		trimmed := strings.TrimSpace(line)
		if trimmed != invertibleDSIOverlay && !strings.HasPrefix(trimmed, invertibleDSIOverlay+",") {
			continue
		}
		matches++
		parts := strings.Split(trimmed, ",")
		keep := []string{parts[0]}
		for _, part := range parts[1:] {
			if part == "invx" || part == "invy" || strings.HasPrefix(part, "invx=") || strings.HasPrefix(part, "invy=") {
				continue
			}
			keep = append(keep, part)
		}
		if angle == 180 {
			keep = append(keep, "invx", "invy")
		}
		updated[i] = strings.Join(keep, ",")
	}
	if matches != 1 {
		return nil, fmt.Errorf("expected exactly one vc4-kms-dsi-7inch overlay, found %d", matches)
	}
	return updated, nil
}

func setTouchRotationOnHost(angle int) (bool, error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		modified, err := setTouchRotationBootLines(lines, angle)
		if err != nil {
			return false, err
		}
		changed := strings.Join(modified, "\n") != strings.Join(lines, "\n")
		if changed {
			if err := writeBootConfigAtomic(path, lines, modified); err != nil {
				return false, err
			}
		}
		return changed, nil
	}
	return false, errors.New("Raspberry Pi boot config was not found")
}
