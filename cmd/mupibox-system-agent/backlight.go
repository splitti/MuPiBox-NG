package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const defaultBacklightClassDir = "/sys/class/backlight"

var displayBacklightMu sync.Mutex

type displayBacklightDeviceStatus struct {
	Name              string `json:"name"`
	MaxBrightness     int    `json:"max_brightness"`
	ActualBrightness  int    `json:"actual_brightness"`
	BrightnessPercent int    `json:"brightness_percent"`
	PowerControl      bool   `json:"power_control"`
	PoweredOff        bool   `json:"powered_off"`
}

type displayBacklightStatus struct {
	HardwareAvailable bool                           `json:"hardware_available"`
	RequestedPower    string                         `json:"requested_power"`
	RequestedPercent  int                            `json:"requested_brightness_percent"`
	Devices           []displayBacklightDeviceStatus `json:"devices"`
}

func readBacklightInt(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", path, err)
	}
	return value, nil
}

func writeBacklightInt(path string, value int) error {
	if err := os.WriteFile(path, []byte(strconv.Itoa(value)+"\n"), 0); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func scaledBacklightBrightness(percent, max int) int {
	value := (percent*max + 50) / 100
	if value < 1 {
		value = 1
	}
	if value > max {
		value = max
	}
	return value
}

func setDisplayBacklightAt(classDir, power string, brightnessPercent int) (displayBacklightStatus, error) {
	power = strings.ToLower(strings.TrimSpace(power))
	if power != "on" && power != "off" {
		return displayBacklightStatus{}, errors.New("display power must be on or off")
	}
	if brightnessPercent < 1 || brightnessPercent > 100 {
		return displayBacklightStatus{}, errors.New("display brightness must be 1..100")
	}

	entries, err := os.ReadDir(classDir)
	if err != nil {
		if os.IsNotExist(err) {
			return displayBacklightStatus{RequestedPower: power, RequestedPercent: brightnessPercent}, nil
		}
		return displayBacklightStatus{}, fmt.Errorf("read backlight class: %w", err)
	}

	status := displayBacklightStatus{
		RequestedPower:   power,
		RequestedPercent: brightnessPercent,
		Devices:          []displayBacklightDeviceStatus{},
	}
	for _, entry := range entries {
		deviceDir := filepath.Join(classDir, entry.Name())
		maxBrightness, maxErr := readBacklightInt(filepath.Join(deviceDir, "max_brightness"))
		if maxErr != nil || maxBrightness <= 0 {
			continue
		}
		brightnessPath := filepath.Join(deviceDir, "brightness")
		target := scaledBacklightBrightness(brightnessPercent, maxBrightness)
		powerPath := filepath.Join(deviceDir, "bl_power")
		powerControl := false

		if power == "on" {
			// Program the desired level while the panel is still blanked,
			// then unblank it. This avoids a full-brightness flash on wake.
			if err := writeBacklightInt(brightnessPath, target); err != nil {
				return status, err
			}
			if _, statErr := os.Stat(powerPath); statErr == nil {
				if err := writeBacklightInt(powerPath, 0); err != nil {
					return status, err
				}
				powerControl = true
			}
		} else {
			// Linux backlight class uses FB_BLANK_POWERDOWN (4) for a real
			// backlight power-down. Touch input is a separate input device,
			// so this does not disable the touchscreen controller.
			if _, statErr := os.Stat(powerPath); statErr == nil {
				if err := writeBacklightInt(powerPath, 4); err == nil {
					powerControl = true
				}
			}
			// Always drive brightness to zero as well. Some Raspberry Pi DSI
			// panels (including the tested Waveshare controller) accept
			// bl_power=4 but still report their previous actual_brightness.
			// Writing zero reliably extinguishes the LEDs while touch remains
			// a separate input device. Wake restores the configured percentage
			// before clearing bl_power, so there is no full-brightness flash.
			if err := writeBacklightInt(brightnessPath, 0); err != nil {
				return status, err
			}
		}

		actual, actualErr := readBacklightInt(filepath.Join(deviceDir, "actual_brightness"))
		if actualErr != nil {
			actual, _ = readBacklightInt(brightnessPath)
		}
		percent := 0
		if maxBrightness > 0 {
			percent = (actual*100 + maxBrightness/2) / maxBrightness
		}
		status.Devices = append(status.Devices, displayBacklightDeviceStatus{
			Name:              entry.Name(),
			MaxBrightness:     maxBrightness,
			ActualBrightness:  actual,
			BrightnessPercent: percent,
			PowerControl:      powerControl,
			PoweredOff:        power == "off",
		})
	}
	status.HardwareAvailable = len(status.Devices) > 0
	return status, nil
}

func setDisplayBacklightOnHost(power string, brightnessPercent int) (displayBacklightStatus, error) {
	displayBacklightMu.Lock()
	defer displayBacklightMu.Unlock()
	return setDisplayBacklightAt(defaultBacklightClassDir, power, brightnessPercent)
}
