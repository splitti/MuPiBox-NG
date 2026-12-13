package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"image/png"
	"math"
	"mupibox/internal/store"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
)

func mqttValidTopic(s string) bool {
	return s != "" && len(s) <= 200 && !strings.HasPrefix(s, "/") && !strings.HasSuffix(s, "/") && !strings.HasPrefix(s, "$") && !strings.Contains(s, "//") && !strings.ContainsAny(s, "+#\x00 \r\n\t")
}
func mqttTopicOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
func mqttValidSegment(s string) bool {
	return len(s) <= 100 && mqttValidTopic(s) && !strings.Contains(s, "/")
}
func (c mqttSettings) classicBase() string {
	return c.ClassicTopic + "/" + c.ClientID + "/" + c.ClientID
}
func (c mqttSettings) availabilityTopic() string {
	if c.Classic {
		return c.classicBase() + "/state"
	}
	return c.Prefix + "/availability"
}
func (c mqttSettings) discoveryRoot() string {
	if c.DiscoveryPrefix != "" {
		return c.DiscoveryPrefix
	}
	return "homeassistant"
}
func (c mqttSettings) idleSeconds() int {
	if c.IdleInterval > 0 {
		return c.IdleInterval
	}
	return c.Interval
}
func (c mqttSettings) keepAliveSeconds() int {
	if c.KeepAlive > 0 {
		return c.KeepAlive
	}
	return 20
}
func mqttClassicCommand(topic, payload string) (string, []byte) {
	payload = strings.TrimSpace(payload)
	var action string
	var data map[string]any
	switch topic {
	case "play/set", "pause/set":
		cmd := strings.TrimSuffix(topic, "/set")
		if payload != cmd {
			return "", nil
		}
		action = "control"
		data = map[string]any{"command": cmd}
	case "volume/set":
		v, e := strconv.ParseFloat(payload, 64)
		if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			return "", nil
		}
		action = "control"
		data = map[string]any{"command": "set_volume", "value": v}
	case "power/set":
		if payload != "shutdown" {
			return "", nil
		}
		action = "power"
		data = map[string]any{"action": "poweroff"}
	case "reboot/set":
		if payload != "reboot" {
			return "", nil
		}
		action = "power"
		data = map[string]any{"action": "reboot"}
	case "user/set":
		if payload == "" || len([]rune(payload)) > 40 {
			return "", nil
		}
		if payload == "box" {
			payload = ""
		}
		action = "profile_change"
		data = map[string]any{"action": "select", "id": payload}
	case "take_screenshot/set":
		if payload != "take_screenshot" {
			return "", nil
		}
		return "screenshot", nil
	default:
		return "", nil
	}
	raw, _ := json.Marshal(data)
	return action, raw
}

// Classic volume is the actual box scale; NG's API uses percentage of the configured maximum.
func (a *API) mqttClassicVolumePayload(raw []byte) []byte {
	var v struct {
		Command string  `json:"command"`
		Value   float64 `json:"value"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Command != "set_volume" || a.Player == nil {
		return raw
	}
	_, maxVolume := a.Player.VolumeLevels()
	if maxVolume <= 0 {
		return raw
	}
	v.Value = math.Min(100, math.Nextafter(v.Value*100/float64(maxVolume), math.Inf(1)))
	out, _ := json.Marshal(v)
	return out
}
func (a *API) mqttClassicValues(ctx context.Context, snapshot map[string]any, tlsEnabled bool) map[string]string {
	result := map[string]string{"power": "on", "reboot": "off", "version": a.Version, "architecture": runtime.GOARCH}
	if name, e := os.Hostname(); e == nil {
		result["hostname"] = name
	}
	if raw, e := os.ReadFile("/proc/device-tree/model"); e == nil && len(raw) <= 1024 {
		result["raspi"] = strings.TrimRight(string(raw), "\x00\n")
	}
	if raw, e := os.ReadFile("/etc/os-release"); e == nil && len(raw) <= 8192 {
		for _, line := range strings.Split(string(raw), "\n") {
			if val, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				result["os"] = strings.Trim(val, "\"")
				break
			}
		}
	}
	set := func(key string, value any) {
		if value != nil {
			result[key] = fmt.Sprint(value)
		} else {
			result[key] = ""
		}
	}
	p, _ := snapshot["playback"].(map[string]any)
	d, _ := snapshot["device"].(map[string]any)
	m, _ := snapshot["metrics"].(map[string]any)
	for _, key := range []string{"album", "title"} {
		if v, ok := p[key].(string); ok && v != "" {
			if result["play_text"] != "" {
				result["play_text"] += "\n"
			}
			result["play_text"] += v
		}
	}
	if _, ok := result["play_text"]; !ok {
		result["play_text"] = ""
	}
	if a.Player != nil {
		if v, ok := p["volume"].(float64); ok {
			_, maximum := a.Player.VolumeLevels()
			set("volume", math.Round(v*float64(maximum)/100))
		}
	}
	set("temperature", m["temperature_c"])
	set("ip", d["ip_address"])
	if ip, ok := d["ip_address"].(string); ok && net.ParseIP(ip) != nil {
		set("admininterface", "http://"+net.JoinHostPort(ip, "8090")+"/admin/")
	} else {
		set("admininterface", nil)
	}
	set("bat_soc", d["battery_percent"])
	set("signal_strength", d["wifi_signal_dbm"])
	sys := a.currentSystemStatus()
	if sys.WiFi.Connected {
		set("signal_quality", sys.WiFi.QualityPercent)
	} else {
		set("signal_quality", nil)
	}
	// Network identifiers should not be sent over anonymous plaintext MQTT.
	if tlsEnabled && sys.WiFi.Connected {
		if ssid := readWirelessSSID(ctx, sys.WiFi.Interface); ssid != "" {
			set("ssid", ssid)
		}
		if nic, err := net.InterfaceByName(sys.WiFi.Interface); err == nil && len(nic.HardwareAddr) > 0 {
			set("mac", nic.HardwareAddr.String())
		}
	}
	a.fanMu.Lock()
	fan := a.fanManager
	a.fanMu.Unlock()
	if fan != nil {
		status := fan.Status()
		if status.LastError == "" && !status.UpdatedAt.IsZero() {
			set("fan", status.DutyPercent)
		}
	}
	if a.Store != nil {
		hat := a.MuPiHATStatus(ctx)
		if hat.HardwareAvailable {
			if hat.BatteryPresent {
				set("battery_connected", 1)
			} else {
				set("battery_connected", 0)
			}
			set("charger_status", hat.ChargerState)
			if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok && settings.MuPiHAT.Enabled {
				if settings.MuPiHAT.SelectedBattery != "" {
					set("bat_type", settings.MuPiHAT.SelectedBattery)
				}
				if state := mqttClassicBatteryState(settings.MuPiHAT, hat); state != "" {
					set("bat_stat", state)
				}
			}
			if hat.InputVoltageMV > 0 {
				set("vbus", hat.InputVoltageMV)
			} else {
				set("vbus", nil)
			}
			if hat.ExternalPower && hat.InputVoltageMV > 0 {
				set("ibus", hat.InputCurrentMA)
			} else {
				set("ibus", nil)
			}
			if hat.BatteryPresent && hat.BatteryVoltageMV > 0 {
				set("vbat", hat.BatteryVoltageMV)
			} else {
				set("vbat", nil)
			}
			if hat.BatteryPresent && (hat.BatteryDischargeSensing || hat.Charging) {
				set("ibat", hat.BatteryCurrentMA)
			} else {
				set("ibat", nil)
			}
			if hat.TemperatureC != nil {
				set("hat_temp", *hat.TemperatureC)
			} else {
				set("hat_temp", nil)
			}
		}
	}
	return result
}
func mqttClassicPNG(raw []byte) ([]byte, error) {
	img, e := jpeg.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	var out bytes.Buffer
	if e = png.Encode(&out, img); e != nil {
		return nil, e
	}
	if out.Len() > 2*1024*1024 {
		return nil, fmt.Errorf("image too large")
	}
	return out.Bytes(), nil
}

// This is a telemetry classification based on configured NG battery thresholds,
// not an assertion that a shutdown has actually been scheduled.
func mqttClassicBatteryState(settings store.MuPiHATSettings, status MuPiHATStatus) string {
	if !status.HardwareAvailable || !status.BatteryPresent || status.BatteryPercent == nil {
		return ""
	}
	percent := policyPercent(status)
	if status.ExternalPower || status.Charging {
		return "OK"
	}
	if settings.BatteryAutoShutdownEnabled && percent <= settings.BatteryShutdownPercent {
		return "SHUTDOWN"
	}
	if settings.BatteryWarningEnabled && percent <= settings.BatteryWarningPercent {
		return "LOW"
	}
	return "OK"
}
