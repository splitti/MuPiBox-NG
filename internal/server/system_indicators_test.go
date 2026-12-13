package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

func TestUISystemIndicatorsHideAbsentHardware(t *testing.T) {
	got := buildUISystemIndicators(SystemStatus{}, false, nil, false, false, nil, nil)
	if got.WiFi.Visible || got.Battery.Visible || got.Fan.Visible {
		t.Fatalf("no connected/configured hardware should show no icons: %+v", got)
	}
}

func TestUISystemIndicatorsWiFiDisconnectedAndSignal(t *testing.T) {
	system := SystemStatus{WiFi: WiFiStatus{Connected: true, Interface: "wlan0", IPv4: "192.168.249.20", QualityPercent: 78, SignalDBM: -57}}
	got := buildUISystemIndicators(system, false, nil, false, false, nil, nil)
	if !got.WiFi.Visible || !got.WiFi.Connected || got.WiFi.QualityPercent != 78 ||
		got.WiFi.SignalDBM == nil || *got.WiFi.SignalDBM != -57 {
		t.Fatalf("connected wireless telemetry was lost: %+v", got.WiFi)
	}

	got = buildUISystemIndicators(SystemStatus{}, true, nil, false, false, nil, nil)
	if !got.WiFi.Visible || got.WiFi.Connected || got.WiFi.SignalDBM != nil || got.WiFi.QualityPercent != 0 {
		t.Fatalf("disconnected adapter must remain visible without fake signal: %+v", got.WiFi)
	}
}

func TestUISystemIndicatorsBatteryAndMissingHat(t *testing.T) {
	percent := 64
	hat := &MuPiHATStatus{Enabled: true, HardwareAvailable: true, BatteryPresent: true, BatteryPercent: &percent, Charging: true, ExternalPower: true}
	got := buildUISystemIndicators(SystemStatus{}, false, hat, true, false, nil, nil)
	if !got.Battery.Visible || !got.Battery.Available || got.Battery.Percent == nil ||
		*got.Battery.Percent != 64 || !got.Battery.Charging || !got.Battery.ExternalPower {
		t.Fatalf("wrong MuPiHAT battery status: %+v", got.Battery)
	}

	hat.HardwareAvailable = false
	got = buildUISystemIndicators(SystemStatus{}, false, hat, true, false, nil, nil)
	if !got.Battery.Visible || got.Battery.Available || got.Battery.Percent != nil || got.Battery.Charging {
		t.Fatalf("configured but unavailable battery must be a warning, not 64%%: %+v", got.Battery)
	}

	got = buildUISystemIndicators(SystemStatus{Battery: BatteryStatus{Available: true, Percent: 42, Charging: true}}, false, nil, false, false, nil, nil)
	if got.Battery.Percent == nil || *got.Battery.Percent != 42 || !got.Battery.Charging {
		t.Fatalf("existing Linux battery telemetry should still work: %+v", got.Battery)
	}
}

func TestUISystemIndicatorsFanPWMIsNotRPM(t *testing.T) {
	temp, cpu := 49.6, 45.2
	fan := &gpio.FanStatus{TemperatureC: temp, DutyPercent: 35, UpdatedAt: time.Now()}
	got := buildUISystemIndicators(SystemStatus{}, false, nil, false, true, fan, &cpu)
	if !got.Fan.Visible || !got.Fan.Available || got.Fan.DutyPercent == nil ||
		*got.Fan.DutyPercent != 35 || got.Fan.Measurement != "pwm_duty" ||
		got.Fan.TemperatureC == nil || *got.Fan.TemperatureC != temp {
		t.Fatalf("fan command/temperature missing: %+v", got.Fan)
	}
	if got.Fan.CPUTemperature == nil || *got.Fan.CPUTemperature != cpu {
		t.Fatalf("CPU temperature missing: %+v", got.Fan)
	}

	fan.LastError = "GPIO write failed"
	got = buildUISystemIndicators(SystemStatus{}, false, nil, false, true, fan, nil)
	if !got.Fan.Visible || got.Fan.Available || got.Fan.DutyPercent != nil {
		t.Fatalf("fan GPIO error should not show a plausible percentage: %+v", got.Fan)
	}
	fan.LastError = ""
	fan.UpdatedAt = time.Now().Add(-time.Minute)
	got = buildUISystemIndicators(SystemStatus{}, false, nil, false, true, fan, nil)
	if got.Fan.Available {
		t.Fatalf("stale fan telemetry should not be shown as current: %+v", got.Fan)
	}
	got = buildUISystemIndicators(SystemStatus{}, false, nil, false, true, nil, nil)
	if !got.Fan.Visible || got.Fan.Available {
		t.Fatalf("configured but stopped fan must retain warning icon: %+v", got.Fan)
	}
}

func TestUISystemIndicatorsBatteryProfiles(t *testing.T) {
	cfg := store.BoxSettings{}
	cfg.MuPiHAT.Enabled = true
	cfg.MuPiHAT.Profiles = []store.BatteryProfile{
		{Name: "USB-C mode (no battery)", V100: 0},
		{Name: "2S", V100: 8350},
	}
	cfg.MuPiHAT.SelectedBattery = "USB-C mode (no battery)"
	if configuredBatteryProfile(cfg) {
		t.Fatal("USB-C mode must hide the battery icon")
	}
	cfg.MuPiHAT.SelectedBattery = "2S"
	if !configuredBatteryProfile(cfg) {
		t.Fatal("configured 2S battery should show")
	}
	cfg.MuPiHAT.Enabled = false
	if configuredBatteryProfile(cfg) {
		t.Fatal("disabled hat must not show the battery icon")
	}
}

func TestUISystemIndicatorsDetectsWirelessHardware(t *testing.T) {
	root := t.TempDir()
	if wifiHardwarePresent(root) {
		t.Fatal("empty sysfs should not contain wireless")
	}
	if err := os.MkdirAll(filepath.Join(root, "wlan0", "phy80211"), 0755); err != nil {
		t.Fatal(err)
	}
	if !wifiHardwarePresent(root) {
		t.Fatal("wireless adapter should be discovered without a live connection")
	}
}

func TestUISystemIndicatorsSSIDAndCarrier(t *testing.T) {
	if got := parseIWSSID("Connected to 00:11:22\n\tSSID: MuPiBox-WLAN\n\tfreq: 2412\n"); got != "MuPiBox-WLAN" {
		t.Fatalf("unexpected SSID: %q", got)
	}
	if got := parseIWSSID("Not connected.\n"); got != "" {
		t.Fatalf("disconnected WLAN must not have an SSID: %q", got)
	}
	root := t.TempDir()
	if wifiCarrierDown(root, "wlan0") {
		t.Fatal("unknown carrier must not be treated as disconnected")
	}
	if err := os.MkdirAll(filepath.Join(root, "wlan0"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wlan0", "carrier"), []byte("0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if !wifiCarrierDown(root, "wlan0") {
		t.Fatal("carrier 0 must show a disconnected WiFi icon")
	}
}

func TestUISystemIndicatorsPublicRoute(t *testing.T) {
	api := &API{System: func() SystemStatus { return SystemStatus{} }}
	mux := http.NewServeMux()
	api.registerUISystemIndicatorsRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/system-indicators", nil))
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status or cache header incorrect: %d %s", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var result uiSystemIndicators
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Battery.Visible || result.Fan.Visible {
		t.Fatalf("nil settings must not create phantom hardware: %+v", result)
	}
}
