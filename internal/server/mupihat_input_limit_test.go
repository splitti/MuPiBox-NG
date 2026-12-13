package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"mupibox/internal/store"
)

func inputLimitTestAPI(t *testing.T, enabled bool, profile store.BatteryProfile, limit int, response map[string]any) (*API, chan map[string]any) {
	t.Helper()
	conn, requests := fakeSystemAgent(t, response)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: enabled, Profiles: []store.BatteryProfile{profile}, SelectedBattery: profile.Name, CurrentLimitMA: limit},
	}); err != nil {
		t.Fatal(err)
	}
	return &API{Connectivity: conn, Store: db}, requests
}

var (
	batteryProfile = store.BatteryProfile{Name: "ENERpower", V100: 8000, V75: 7700, V50: 7300, V25: 6900, V0: 6000}
	usbCProfile    = store.BatteryProfile{Name: "USB-C mode (no battery)", V100: 1, V75: 1, V50: 1, V25: 1, V0: 1}
)

func TestStatusSendsConfiguredInputCurrentLimitForBatteryProfiles(t *testing.T) {
	for _, limit := range []int{1790, 2200, 2700} {
		a, requests := inputLimitTestAPI(t, true, batteryProfile, limit, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
			"InputCurrentLimitMA": limit, "InputCurrentTargetMA": limit, "InputCurrentLimitApplied": true, "InputCurrentRegulating": true,
		})})
		status := a.MuPiHATStatus(context.Background())
		request := <-requests
		if request["action"] != "mupihat-telemetry" || request["expected_battery_cells"] != float64(2) || request["input_current_limit_ma"] != float64(limit) {
			t.Fatalf("limit %d: agent request %#v", limit, request)
		}
		if !status.HardwareAvailable || status.InputCurrentLimitMA != limit || status.InputCurrentTargetMA != limit ||
			!status.InputCurrentLimitApplied || !status.InputCurrentRegulating || status.InputCurrentLimitError != "" {
			t.Fatalf("limit %d: status %#v", limit, status)
		}
	}
}

func TestStatusNeverCapsTheInputInUSBCModeWithoutBattery(t *testing.T) {
	a, requests := inputLimitTestAPI(t, true, usbCProfile, 1790, map[string]any{"ok": true, "data": telemetryJSON(t, nil)})
	a.MuPiHATStatus(context.Background())
	request := <-requests
	if _, present := request["input_current_limit_ma"]; present {
		t.Fatalf("USB-C mode has no battery buffer; no limit may be sent: %#v", request)
	}
	if _, present := request["expected_battery_cells"]; present {
		t.Fatalf("unexpected cell hint: %#v", request)
	}
}

func TestDisabledMuPiHATNeverTouchesTheCharger(t *testing.T) {
	a, requests := inputLimitTestAPI(t, false, batteryProfile, 2700, map[string]any{"ok": true, "data": telemetryJSON(t, nil)})
	status := a.MuPiHATStatus(context.Background())
	if status.Enabled || status.HardwareAvailable {
		t.Fatalf("status %#v", status)
	}
	select {
	case request := <-requests:
		t.Fatalf("disabled MuPiHAT must not call the agent: %#v", request)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestStatusSurfacesAFailedInputLimitWriteWithoutLosingTelemetry(t *testing.T) {
	a, _ := inputLimitTestAPI(t, true, batteryProfile, 2700, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
		"BatteryVoltageMV": 7000, "BatteryPresent": true, "InputCurrentTargetMA": 2700, "InputCurrentLimitMA": 2240,
		"InputCurrentLimitError": "IINDPM read-back mismatch: wrote 2700 mA, chip holds 2240 mA",
	})})
	status := a.MuPiHATStatus(context.Background())
	if !status.HardwareAvailable || status.BatteryVoltageMV != 7000 {
		t.Fatalf("battery telemetry must survive: %#v", status)
	}
	if status.InputCurrentLimitMA != 2240 || status.InputCurrentTargetMA != 2700 || status.InputCurrentLimitError == "" {
		t.Fatalf("configured/readback/error must all be visible: %#v", status)
	}
}

func TestChangingTheLimitInSettingsReachesTheChargerImmediately(t *testing.T) {
	a, requests := inputLimitTestAPI(t, true, batteryProfile, 1790, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
		"InputCurrentTargetMA": 2700, "InputCurrentLimitMA": 2700, "InputCurrentLimitApplied": true,
	})})
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.MuPiHAT.CurrentLimitMA = 2700
	raw, _ := json.Marshal(settings)
	w := ttsRequest(t, a.Handler(), "PUT", "/api/admin/settings", string(raw))
	if w.Code != 200 {
		t.Fatalf("save failed: %d %s", w.Code, w.Body.String())
	}
	select {
	case request := <-requests:
		if request["input_current_limit_ma"] != float64(2700) {
			t.Fatalf("new limit not sent to the agent right after saving: %#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("saving a new input current limit must apply it immediately")
	}
	stored, _, _ := a.Store.LoadBoxSettings()
	if stored.MuPiHAT.CurrentLimitMA != 2700 {
		t.Fatalf("stored limit %d", stored.MuPiHAT.CurrentLimitMA)
	}
}

func TestSavingARefusedLimitReportsAWarningToTheAdmin(t *testing.T) {
	a, _ := inputLimitTestAPI(t, true, batteryProfile, 1790, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
		"InputCurrentTargetMA": 2200, "InputCurrentLimitMA": 2240, "InputCurrentLimitError": "write IINDPM: remote I/O error",
	})})
	settings, _, _ := a.Store.LoadBoxSettings()
	settings.MuPiHAT.CurrentLimitMA = 2200
	raw, _ := json.Marshal(settings)
	w := ttsRequest(t, a.Handler(), "PUT", "/api/admin/settings", string(raw))
	if w.Code != 200 {
		t.Fatalf("save failed: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Warnings []string `json:"runtime_warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Warnings) == 0 || response.Warnings[0] != "MuPiHAT input current limit: write IINDPM: remote I/O error" {
		t.Fatalf("warnings = %#v", response.Warnings)
	}
}
