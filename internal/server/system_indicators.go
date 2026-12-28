package server

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

// The public library on port 80 and the authenticated Admin UI share this
// small, read-only status payload. It deliberately contains no settings,
// secrets, hardware configuration paths or unverified RPM measurements.
type uiWiFiIndicator struct {
	Visible        bool   `json:"visible"`
	Connected      bool   `json:"connected"`
	Interface      string `json:"interface,omitempty"`
	SSID           string `json:"ssid,omitempty"`
	IPv4           string `json:"ipv4,omitempty"`
	QualityPercent int    `json:"quality_percent"`
	SignalDBM      *int   `json:"signal_dbm,omitempty"`
}

type uiBatteryIndicator struct {
	Visible       bool `json:"visible"`
	Available     bool `json:"available"`
	Percent       *int `json:"percent,omitempty"`
	Charging      bool `json:"charging"`
	ExternalPower bool `json:"external_power"`
}

type uiFanIndicator struct {
	Visible        bool     `json:"visible"`
	Available      bool     `json:"available"`
	DutyPercent    *int     `json:"duty_percent,omitempty"`
	TemperatureC   *float64 `json:"temperature_c,omitempty"`
	CPUTemperature *float64 `json:"cpu_temperature_c,omitempty"`
	// PWM is a commanded duty cycle, not a tachometer reading.
	Measurement string `json:"measurement,omitempty"`
}

type uiSystemIndicators struct {
	WiFi         uiWiFiIndicator    `json:"wifi"`
	Battery      uiBatteryIndicator `json:"battery"`
	Fan          uiFanIndicator     `json:"fan"`
	VPNConnected bool               `json:"vpn_connected,omitempty"`
}

func clampIndicatorPercent(n int) int {
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

// WiFi hardware remains visible after the network disconnects so its icon
// can signal a fault. os.Stat follows the sysfs symlinks used on Raspberry Pi.
func wifiHardwarePresent(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		for _, sub := range []string{"wireless", "phy80211"} {
			if _, err := os.Stat(filepath.Join(root, entry.Name(), sub)); err == nil {
				return true
			}
		}
	}
	return false
}

// The SSID is optional; it cannot be reconstructed from /proc/net/wireless.
// Query the local link without enabling an adapter or changing WiFi settings.
func parseIWSSID(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "SSID: ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "SSID: "))
		}
	}
	return ""
}

func queryWirelessSSID(parent context.Context, iface string) string {
	if iface == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(parent, 600*time.Millisecond)
	defer cancel()
	// "iw" is available on most DietPi images. Missing tools just mean
	// we omit the network name rather than misreporting it.
	if _, err := exec.LookPath("iw"); err == nil {
		if raw, err := exec.CommandContext(ctx, "iw", "dev", iface, "link").Output(); err == nil {
			return parseIWSSID(string(raw))
		}
	}
	if _, err := exec.LookPath("iwgetid"); err == nil {
		if raw, err := exec.CommandContext(ctx, "iwgetid", iface, "--raw").Output(); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

// /proc/net/wireless may list an interface with zero quality even after
// disassociation. Carrier=0 is definitive and must be shown as disconnected.
func wifiCarrierDown(root, iface string) bool {
	if iface == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(root, iface, "carrier"))
	return err == nil && strings.TrimSpace(string(raw)) == "0"
}

func configuredBatteryProfile(settings store.BoxSettings) bool {
	if !settings.MuPiHAT.Enabled {
		return false
	}
	for _, profile := range settings.MuPiHAT.Profiles {
		if profile.Name == settings.MuPiHAT.SelectedBattery {
			// USB-C/no-battery profiles don't have a real 2S voltage curve.
			return profile.V100 >= 3000
		}
	}
	return false
}

func buildUISystemIndicators(system SystemStatus, wifiPresent bool, hat *MuPiHATStatus, batteryConfigured, fanConfigured bool, fanStatus *gpio.FanStatus, cpuTemp *float64) uiSystemIndicators {
	result := uiSystemIndicators{}
	result.WiFi.Visible = wifiPresent || system.WiFi.Connected
	if result.WiFi.Visible {
		result.WiFi.Connected = system.WiFi.Connected
		result.WiFi.Interface = system.WiFi.Interface
		result.WiFi.IPv4 = system.WiFi.IPv4
		if system.WiFi.Connected {
			result.WiFi.QualityPercent = clampIndicatorPercent(system.WiFi.QualityPercent)
			if system.WiFi.SignalDBM != 0 {
				dbm := system.WiFi.SignalDBM
				result.WiFi.SignalDBM = &dbm
			}
		}
	}

	result.Battery.Visible = batteryConfigured || system.Battery.Available
	if hat != nil && batteryConfigured {
		result.Battery.Available = hat.HardwareAvailable && hat.BatteryPresent && hat.BatteryPercent != nil
		if result.Battery.Available {
			percent := clampIndicatorPercent(*hat.BatteryPercent)
			result.Battery.Percent = &percent
			result.Battery.Charging = hat.Charging
			result.Battery.ExternalPower = hat.ExternalPower
		}
	} else if system.Battery.Available {
		percent := clampIndicatorPercent(system.Battery.Percent)
		result.Battery.Available = true
		result.Battery.Percent = &percent
		result.Battery.Charging = system.Battery.Charging
	}

	result.Fan.Visible = fanConfigured
	if fanConfigured && fanStatus != nil && !fanStatus.UpdatedAt.IsZero() &&
		time.Since(fanStatus.UpdatedAt) <= 30*time.Second && fanStatus.LastError == "" {
		result.Fan.Available = true
		duty := clampIndicatorPercent(fanStatus.DutyPercent)
		result.Fan.DutyPercent = &duty
		temp := fanStatus.TemperatureC
		result.Fan.TemperatureC = &temp
		result.Fan.CPUTemperature = cpuTemp
		result.Fan.Measurement = "pwm_duty"
	}
	return result
}

func (a *API) uiIndicators(ctx context.Context) uiSystemIndicators {
	system := readSystemStatus()
	if a.System != nil {
		system = a.System()
	}
	wifiPresent := wifiHardwarePresent("/sys/class/net")
	if wifiCarrierDown("/sys/class/net", system.WiFi.Interface) {
		system.WiFi.Connected = false
	}

	var batteryConfigured, fanConfigured bool
	var hat *MuPiHATStatus
	if a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			batteryConfigured = configuredBatteryProfile(settings)
			fanConfigured = settings.Fan.Enabled
		}
	}
	if batteryConfigured {
		status := a.MuPiHATStatus(ctx) // uses NG's shared I2C telemetry cache
		hat = &status
	}

	var fanStatus *gpio.FanStatus
	var cpuTemp *float64
	if fanConfigured {
		a.fanMu.Lock()
		manager := a.fanManager
		a.fanMu.Unlock()
		if manager != nil {
			status := manager.Status()
			fanStatus = &status
			if temp, err := readCPUTemperature(); err == nil {
				cpuTemp = &temp
			}
		}
	}

	indicators := buildUISystemIndicators(system, wifiPresent, hat, batteryConfigured, fanConfigured, fanStatus, cpuTemp)
	indicators.VPNConnected = a.wireGuardConnected()
	if indicators.WiFi.Connected {
		indicators.WiFi.SSID = readWirelessSSID(ctx, indicators.WiFi.Interface)
	}
	return indicators
}

func (a *API) registerUISystemIndicatorsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ui/system-indicators", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, a.uiIndicators(ctx))
	})
}
