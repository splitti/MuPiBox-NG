package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// fakeSystemAgentCounting is fakeSystemAgent plus an atomic counter of how
// many connections the fake agent actually accepted, for asserting a
// cache avoided a redundant hardware read. The counter is bumped before
// the response is written, so by the time the client's round trip
// completes the increment has already happened-before that (same
// underlying socket write/read pair) -- safe to read with Load() right
// after the client call returns.
func fakeSystemAgentCounting(t *testing.T, response map[string]any) (*connectivity.Manager, *atomic.Int32) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var counter atomic.Int32
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			func() {
				defer connection.Close()
				var request map[string]any
				_ = json.NewDecoder(connection).Decode(&request)
				counter.Add(1)
				_ = json.NewEncoder(connection).Encode(response)
			}()
		}
	}()
	return &connectivity.Manager{AgentSocket: socket}, &counter
}

func enabledMuPiHATStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMuPiHATSoftResetEndpointUsesSystemAgent(t *testing.T) {
	conn, requests := fakeSystemAgent(t, map[string]any{"ok": true})
	a := &API{Connectivity: conn, Store: enabledMuPiHATStore(t)}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/mupihat/soft-reset", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	request := <-requests
	if request["action"] != "mupihat-soft-reset" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestMuPiHATSoftResetEndpointRejectsDisabledHAT(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: false},
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/mupihat/soft-reset", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for disabled MuPiHAT, got %d: %s", w.Code, w.Body.String())
	}
}

func TestMuPiHATStatusEndpointUnavailableWithoutConnectivity(t *testing.T) {
	a := &API{Store: enabledMuPiHATStore(t)}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	if w.Code != 200 {
		t.Fatalf("status endpoint itself should still be 200 even when hardware is unavailable, got %d: %s", w.Code, w.Body.String())
	}
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.HardwareAvailable {
		t.Fatal("expected hardware_available=false without a connectivity manager")
	}
	if status.Error == "" {
		t.Fatal("expected a clear error message")
	}
}

func TestMuPiHATStatusEndpointSurfacesAgentError(t *testing.T) {
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": false, "error": "mupihat not reachable"})
	a := &API{Connectivity: conn, Store: enabledMuPiHATStore(t)}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.HardwareAvailable || status.Error != "mupihat not reachable" {
		t.Fatalf("unexpected status: %#v", status)
	}
	// The UI must never hang or crash on missing hardware: a clean JSON
	// response with hardware_available=false is the whole contract.
	if w.Code != 200 {
		t.Fatalf("expected 200 even on hardware error, got %d", w.Code)
	}
}

func telemetryJSON(t *testing.T, fields map[string]any) string {
	t.Helper()
	base := map[string]any{
		"BatteryVoltageMV": 0, "BatteryCurrentMA": 0, "InputVoltageMV": 0, "InputCurrentMA": 0,
		"TemperatureC": 0.0, "ChargeState": 0, "BatteryPresent": false, "ExternalPowerPresent": false,
		"ACPresent": false, "VBUSPresent": false, "WatchdogTimeoutStage": 5, "WatchdogExpired": false,
		"CellCount": 2, "ADCEnabled": true, "MinimalSystemVoltageMV": 7000, "ChargeVoltageLimitMV": 8400,
		"ChargeCurrentLimitMA": 2000, "InputCurrentLimitMA": 2240,
	}
	for k, v := range fields {
		base[k] = v
	}
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func setupMuPiHATTestAPI(t *testing.T, telemetryFields map[string]any, profile store.BatteryProfile, selected string) *API {
	t.Helper()
	oldEstimate := batteryEstimatePath
	batteryEstimatePath = filepath.Join(t.TempDir(), "battery-estimate.json")
	t.Cleanup(func() { batteryEstimatePath = oldEstimate })
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": true, "data": telemetryJSON(t, telemetryFields)})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: true, Profiles: []store.BatteryProfile{profile}, SelectedBattery: selected},
	}); err != nil {
		t.Fatal(err)
	}
	return &API{Connectivity: conn, Store: db}
}

func TestMuPiHATStatusComputesBatteryPercentFromProfile(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{"BatteryVoltageMV": 7800, "BatteryPresent": true}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.BatteryPercent == nil || *status.BatteryPercent != 75 {
		t.Fatalf("expected battery_percent=75, got %#v", status.BatteryPercent)
	}
}

func TestMuPiHATStatusOmitsPercentWithoutBatteryPresent(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{"BatteryVoltageMV": 7800, "BatteryPresent": false}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.BatteryPercent != nil {
		t.Fatalf("expected no fabricated battery_percent without a battery present, got %v", *status.BatteryPercent)
	}
}

func TestMuPiHATStatusChargingVsExternalPowerOnly(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	// ChargeState 7 = "Charge Termination Done": external power present,
	// battery full, but NOT actively charging right now.
	a := setupMuPiHATTestAPI(t, map[string]any{
		"BatteryVoltageMV": 8100, "BatteryPresent": true, "ExternalPowerPresent": true, "ChargeState": 7,
	}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Charging {
		t.Fatal("expected charging=false when charge is already done (external power present, not delivering current)")
	}
	if !status.ExternalPower {
		t.Fatal("expected external_power=true")
	}
	if status.ChargerState != "done" {
		t.Fatalf("expected charger_state=done, got %q", status.ChargerState)
	}
}

func TestMuPiHATStatusActivelyCharging(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{
		"BatteryVoltageMV": 7500, "BatteryPresent": true, "ExternalPowerPresent": true, "ChargeState": 3, "BatteryCurrentMA": 800,
	}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Charging || status.ChargerState != "fast_charge" {
		t.Fatalf("expected actively charging (fast_charge), got %#v", status)
	}
}

func TestMuPiHATStatusBatteryOnlyNoExternalPower(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{
		"BatteryVoltageMV": 7000, "BatteryPresent": true, "ExternalPowerPresent": false, "ChargeState": 0, "BatteryCurrentMA": -300,
		"IBATDischargeSensing": true,
	}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Charging || status.ExternalPower {
		t.Fatalf("expected pure battery operation, got %#v", status)
	}
	// 7000 mV under a 300 mA load: raw 25 %, the resting voltage
	// 7000+300*0.2 = 7060 mV is 29 % (default resistance 200 mOhm).
	if status.BatteryPercentRaw == nil || *status.BatteryPercentRaw != 25 {
		t.Fatalf("expected battery_percent_raw=25, got %#v", status.BatteryPercentRaw)
	}
	if status.BatteryPercent == nil || *status.BatteryPercent != 29 || status.BatteryOCVMV != 7060 {
		t.Fatalf("expected battery_percent=29 at 7060 mV, got %#v / %d", status.BatteryPercent, status.BatteryOCVMV)
	}
}

func TestMuPiHATStatusCriticallyLowBattery(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{
		"BatteryVoltageMV": 6600, "BatteryPresent": true, "ExternalPowerPresent": false, "ChargeState": 0, "BatteryCurrentMA": -150,
	}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	// 6600 mV + 150 mA * 0.2 Ohm = 6630 mV, still below V0. A voltage at or below V0 clamps to 0% rather than going negative or
	// erroring -- the UI must be able to show a clear "critical" state.
	if status.BatteryPercent == nil || *status.BatteryPercent != 0 {
		t.Fatalf("expected battery_percent=0 at the V0 floor, got %#v", status.BatteryPercent)
	}
	if status.Charging {
		t.Fatal("expected charging=false on battery-only critical power")
	}
}

func TestMuPiHATStatusRequests2SForBatteryProfile(t *testing.T) {
	conn, requests := fakeSystemAgent(t, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
		"BatteryPresent": true, "BatteryVoltageMV": 7800,
	})})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	profile := store.BatteryProfile{Name: "Test 2S", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: true, Profiles: []store.BatteryProfile{profile}, SelectedBattery: profile.Name},
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	_ = a.MuPiHATStatus(context.Background())
	request := <-requests
	if request["expected_battery_cells"] != float64(2) {
		t.Fatalf("expected 2S hint for battery profile, got %#v", request)
	}
}

func TestMuPiHATStatusUSBOnlyProfileDoesNotRequestCellCorrection(t *testing.T) {
	conn, requests := fakeSystemAgent(t, map[string]any{"ok": true, "data": telemetryJSON(t, nil)})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	profile := store.BatteryProfile{Name: "USB-C mode (no battery)", V100: 1, V75: 1, V50: 1, V25: 1, V0: 1}
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: true, Profiles: []store.BatteryProfile{profile}, SelectedBattery: profile.Name},
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	_ = a.MuPiHATStatus(context.Background())
	request := <-requests
	if _, exists := request["expected_battery_cells"]; exists {
		t.Fatalf("USB-C/no-battery profile must not request CELL correction, got %#v", request)
	}
}

func TestMuPiHATStatusDisabledSkipsHardwareRead(t *testing.T) {
	conn, calls := fakeSystemAgentCounting(t, map[string]any{"ok": true, "data": telemetryJSON(t, map[string]any{
		"BatteryVoltageMV": 7500, "BatteryPresent": true,
	})})
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		MuPiHAT: store.MuPiHATSettings{Enabled: false},
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Connectivity: conn, Store: db}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.HardwareAvailable {
		t.Fatalf("disabled MuPiHAT must stay hidden/unavailable, got %#v", status)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("disabled MuPiHAT must not read hardware, got %d agent calls", got)
	}
}

func TestMuPiHATStatusReportsWatchdogObservedNotManaged(t *testing.T) {
	profile := store.BatteryProfile{Name: "Test", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700}
	a := setupMuPiHATTestAPI(t, map[string]any{"WatchdogTimeoutStage": 5, "WatchdogExpired": false}, profile, "Test")
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/status", "")
	var status MuPiHATStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.WatchdogTimeoutStage != "40s" {
		t.Fatalf("expected watchdog_timeout_stage=40s, got %q", status.WatchdogTimeoutStage)
	}
	if status.WatchdogExpired {
		t.Fatal("expected watchdog_expired=false")
	}
}

func TestMuPiHATStatusCachesWithinTTL(t *testing.T) {
	conn, calls := fakeSystemAgentCounting(t, map[string]any{"ok": true, "data": telemetryJSON(t, nil)})
	a := &API{Connectivity: conn, Store: enabledMuPiHATStore(t)}
	a.MuPiHATStatus(context.Background())
	a.MuPiHATStatus(context.Background())
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected the second call within the TTL to reuse the cache, got %d hardware reads", got)
	}
}
