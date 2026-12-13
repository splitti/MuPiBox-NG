package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"mupibox/internal/bootconfig"
	"mupibox/internal/store"
)

const fanPWMOverlay = "dtoverlay=pwm-2chan,pin=12,func=4,pin2=13,func2=4"
const fanPWMBegin = "# BEGIN MUPIBOX-NG FAN HARDWARE PWM"
const fanPWMEnd = "# END MUPIBOX-NG FAN HARDWARE PWM"

type fanPWMStatus struct {
	Managed        bool   `json:"managed"`
	CanDisable     bool   `json:"can_disable"`
	Supported      bool   `json:"supported"`
	Configured     bool   `json:"configured"`
	Active         bool   `json:"active"`
	CanEnable      bool   `json:"can_enable"`
	RebootRequired bool   `json:"reboot_required"`
	FanPin         int    `json:"fan_pin"`
	LEDPin         int    `json:"led_pin,omitempty"`
	ConfigPath     string `json:"config_path,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

func supportedFanPWMModel(model string) bool {
	return strings.HasPrefix(model, "Raspberry Pi 3 ") ||
		strings.HasPrefix(model, "Raspberry Pi 4 ") ||
		strings.HasPrefix(model, "Raspberry Pi Compute Module 4 ")
}

func fanPWMSettingsError(s store.BoxSettings) error {
	if !s.Fan.Enabled || (s.Fan.Pin != 12 && s.Fan.Pin != 13) {
		return errors.New("hardware PWM requires an enabled fan on GPIO12 or GPIO13")
	}
	onPWM := func(pin int) bool { return pin == 12 || pin == 13 }
	if s.Rotary.Enabled && (onPWM(s.Rotary.ClockPin) || onPWM(s.Rotary.DataPin) || onPWM(s.Rotary.PressPin)) {
		return errors.New("GPIO12/13 is reserved by the rotary encoder")
	}
	if s.Buttons.Enabled {
		for _, button := range []store.GPIOButtonPin{s.Buttons.PlayPause, s.Buttons.Previous, s.Buttons.Next, s.Buttons.VolumeUp, s.Buttons.VolumeDown} {
			if !button.Disabled && onPWM(button.Pin) {
				return errors.New("GPIO12/13 is reserved by a hardware button")
			}
			if button.LED.Enabled && onPWM(button.LED.Pin) {
				return errors.New("GPIO12/13 is reserved by a button LED")
			}
		}
	}
	if s.Buttons.PowerLED.Enabled && onPWM(s.Buttons.PowerLED.Pin) && s.Buttons.PowerLED.Pin == s.Fan.Pin {
		return errors.New("fan and power LED must not share the same GPIO pin")
	}
	return nil
}

func fanPWMFileStatus(raw []byte) (bool, string) {
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	statuses := bootconfig.ComputeStatus(lines, fanPWMBegin, fanPWMEnd, []string{fanPWMOverlay})
	configured := bootconfig.Configured(statuses)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		key, ok := bootconfig.Key(trimmed)
		if !ok {
			continue
		}
		if key == "dtoverlay:pwm" || key == "dtoverlay:pwm-pi5" {
			return false, "An existing PWM overlay may conflict"
		}
		if key == "dtoverlay:pwm-2chan" && trimmed != fanPWMOverlay {
			return false, "An existing PWM overlay uses different pins"
		}
	}
	if configured {
		return true, ""
	}
	return false, ""
}

func collectFanPWMStatus(s store.BoxSettings, model string, configPath string, raw []byte, active bool) fanPWMStatus {
	st := fanPWMStatus{FanPin: s.Fan.Pin, Supported: supportedFanPWMModel(model), ConfigPath: configPath, Active: active}
	if s.Buttons.PowerLED.Enabled {
		st.LEDPin = s.Buttons.PowerLED.Pin
	}
	if configPath != "" {
		st.Configured, st.Reason = fanPWMFileStatus(raw)
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		begin, end := bootconfig.FindBlock(lines, fanPWMBegin, fanPWMEnd)
		if begin >= 0 && end == begin+2 && strings.TrimSpace(lines[begin+1]) == fanPWMOverlay {
			st.Managed = true
			st.CanDisable = true
		}
	}
	// Removing the firmware overlay has no effect on live pin mux until reboot.
	st.RebootRequired = (st.Configured && !active) || (!st.Configured && active)
	if !st.Supported {
		if st.Reason == "" {
			st.Reason = "Hardware PWM automatic setup supports Raspberry Pi 3/4 or CM4"
		}
		return st
	}
	if !st.Configured {
		if err := fanPWMSettingsError(s); err != nil && st.Reason == "" {
			st.Reason = err.Error()
		}
		if configPath == "" {
			st.Reason = "Raspberry Pi boot configuration unavailable"
		}
		st.CanEnable = st.Reason == ""
	}
	return st
}

func (a *API) fanPWMStatus() fanPWMStatus {
	s, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		return fanPWMStatus{Reason: err.Error()}
	}
	modelRaw, _ := os.ReadFile("/proc/device-tree/model")
	path := mupihatCoreConfigPath()
	var raw []byte
	if path != "" {
		raw, _ = os.ReadFile(path)
	}
	a.fanMu.Lock()
	manager := a.fanManager
	a.fanMu.Unlock()
	active := manager != nil && manager.UsingHardwarePWM()
	return collectFanPWMStatus(s, strings.Trim(string(modelRaw), "\x00 \r\n"), path, raw, active)
}

func (a *API) registerFanPWMRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/fan/pwm", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.fanPWMStatus())
	})
	mux.HandleFunc("DELETE /api/admin/fan/pwm", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("hardware PWM setup unavailable"))
			return
		}
		status := a.fanPWMStatus()
		if !status.CanDisable {
			problem(w, http.StatusConflict, errors.New("only MuPiBox-managed PWM overlays may be removed"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		result, err := a.Connectivity.DisableFanPWM(ctx)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		updated := a.fanPWMStatus()
		updated.RebootRequired = result.Changed || updated.RebootRequired
		jsonResponse(w, http.StatusOK, updated)
	})
	mux.HandleFunc("POST /api/admin/fan/pwm", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("hardware PWM setup unavailable"))
			return
		}
		status := a.fanPWMStatus()
		if !status.CanEnable {
			problem(w, http.StatusConflict, errors.New("hardware PWM cannot be enabled: "+status.Reason))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		result, err := a.Connectivity.ConfigureFanPWM(ctx, status.FanPin)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		updated := a.fanPWMStatus()
		updated.RebootRequired = result.Changed || updated.RebootRequired
		jsonResponse(w, http.StatusOK, updated)
	})
}
