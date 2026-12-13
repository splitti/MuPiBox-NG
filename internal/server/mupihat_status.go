package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"mupibox/internal/mupihat"
)

// mupihatCacheTTL bounds how often GET /api/mupihat/status actually reads
// the hardware: battery values change slowly (docs/spotify.md's Phase 4
// note), and any number of admin/QML clients polling independently must
// never turn into a stampede of I2C reads -- they all share this one
// cached value instead. No dedicated background goroutine/ticker exists
// for this: the cache is refreshed lazily, only when something asks and
// finds it stale.
const mupihatCacheTTL = 3 * time.Second

// MuPiHATStatus is the normalized, filtered telemetry MuPiBox-NG exposes --
// never the raw BQ25792 register dump (see docs/mupihat.md's admin UI
// requirement). BatteryPercent is nil when it cannot be computed (no
// battery profile selected, or the chip reports no battery present) rather
// than a fabricated number.
type MuPiHATStatus struct {
	Enabled           bool      `json:"enabled"`
	HardwareAvailable bool      `json:"hardware_available"`
	Error             string    `json:"error,omitempty"`
	LastUpdate        time.Time `json:"last_update"`
	BatteryPercent    *int      `json:"battery_percent,omitempty"`
	// BatteryPercentRaw is the uncompensated percentage of the terminal
	// voltage; BatteryOCVMV the estimated resting voltage behind
	// BatteryPercent (see battery_estimate.go).
	BatteryPercentRaw        *int `json:"battery_percent_raw,omitempty"`
	BatteryOCVMV             int  `json:"battery_ocv_mv,omitempty"`
	BatteryResistanceMOhm    int  `json:"battery_resistance_mohm,omitempty"`
	BatteryResistanceLearned bool `json:"battery_resistance_learned,omitempty"`
	// BatteryDischargeSensing: the charger measures the discharge current
	// (EN_IBAT); without it the load cannot be compensated on battery.
	BatteryDischargeSensing bool     `json:"battery_discharge_sensing"`
	BatteryVoltageMV        int      `json:"battery_voltage_mv,omitempty"`
	BatteryCurrentMA        int      `json:"battery_current_ma,omitempty"`
	BatteryPresent          bool     `json:"battery_present"`
	Charging                bool     `json:"charging"`
	ExternalPower           bool     `json:"external_power"`
	ChargerState            string   `json:"charger_state,omitempty"`
	InputVoltageMV          int      `json:"input_voltage_mv,omitempty"`
	InputCurrentMA          int      `json:"input_current_ma,omitempty"`
	TemperatureC            *float64 `json:"temperature_c,omitempty"`
	WatchdogTimeoutStage    string   `json:"watchdog_timeout_stage,omitempty"`
	WatchdogExpired         bool     `json:"watchdog_expired,omitempty"`
	CellCount               int      `json:"cell_count,omitempty"`
	ADCEnabled              bool     `json:"adc_enabled"`
	MinimalSystemVoltageMV  int      `json:"minimal_system_voltage_mv,omitempty"`
	ChargeVoltageLimitMV    int      `json:"charge_voltage_limit_mv,omitempty"`
	ChargeCurrentLimitMA    int      `json:"charge_current_limit_ma,omitempty"`
	InputCurrentLimitMA     int      `json:"input_current_limit_ma,omitempty"`
	RecoveryPerformed       bool     `json:"recovery_performed,omitempty"`
	RecoveryReason          string   `json:"recovery_reason,omitempty"`
	// Input current limit (IINDPM) management: the configured profile NG asked
	// the charger for (0 = not applied, e.g. USB-C mode without battery), what
	// the chip really holds is InputCurrentLimitMA, and InputCurrentRegulating
	// says the limit is what currently holds the input current back.
	InputCurrentTargetMA     int    `json:"input_current_target_ma,omitempty"`
	InputCurrentRegulating   bool   `json:"input_current_regulating,omitempty"`
	InputCurrentLimitApplied bool   `json:"input_current_limit_applied,omitempty"`
	InputCurrentLimitError   string `json:"input_current_limit_error,omitempty"`
}

// isActivelyCharging reports whether the chip is currently delivering
// charge current -- ChargeDone/ChargeNotCharging both mean "not charging
// right now" even though ChargeDone typically implies external power is
// present and the battery is simply full (see docs/mupihat.md's charging
// UI states: "100% + Netzbetrieb" vs "87% + Charging").
func isActivelyCharging(state mupihat.ChargeState) bool {
	switch state {
	case mupihat.ChargeTrickle, mupihat.ChargePreCharge, mupihat.ChargeFastCharge, mupihat.ChargeTaper, mupihat.ChargeTopOff:
		return true
	default:
		return false
	}
}

// muPiHATRuntime is what the agent needs besides "is it enabled": the battery
// cell count to protect and the input current limit profile to keep applied.
type muPiHATRuntime struct {
	Enabled              bool
	ExpectedBatteryCells int
	InputCurrentLimitMA  int
}

func (a *API) muPiHATRuntimeConfig() muPiHATRuntime {
	if a.Store == nil {
		return muPiHATRuntime{}
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return muPiHATRuntime{}
	}
	runtime := muPiHATRuntime{Enabled: settings.MuPiHAT.Enabled}
	// MuPiHAT V3.x battery operation is 2S. The explicit USB-C/no-battery
	// profile deliberately leaves the charger's CELL latch untouched -- and its
	// input current limit: without a battery the system has no buffer, so a
	// configured cap could brown the Pi out. Only a real battery profile gets
	// the configured IINDPM profile.
	for _, profile := range settings.MuPiHAT.Profiles {
		if profile.Name == settings.MuPiHAT.SelectedBattery && profile.V100 >= 3000 {
			runtime.ExpectedBatteryCells = 2
			if mupihat.ValidInputCurrentProfile(settings.MuPiHAT.CurrentLimitMA) {
				runtime.InputCurrentLimitMA = settings.MuPiHAT.CurrentLimitMA
			}
			break
		}
	}
	return runtime
}

// invalidateMuPiHATCache drops the cached telemetry so the next status request
// reads the hardware (and therefore applies a changed input current limit).
func (a *API) invalidateMuPiHATCache() {
	a.mupihatCacheMu.Lock()
	a.mupihatCacheAt = time.Time{}
	a.mupihatCacheValue = MuPiHATStatus{}
	a.mupihatCacheMu.Unlock()
}

func (a *API) fetchMuPiHATStatus(ctx context.Context) MuPiHATStatus {
	now := time.Now()
	runtime := a.muPiHATRuntimeConfig()
	if !runtime.Enabled {
		return MuPiHATStatus{Enabled: false, HardwareAvailable: false, LastUpdate: now}
	}
	if a.Connectivity == nil {
		return MuPiHATStatus{Enabled: true, HardwareAvailable: false, Error: "system agent unavailable", LastUpdate: now}
	}
	telemetry, err := a.Connectivity.MuPiHATTelemetry(ctx, runtime.ExpectedBatteryCells, runtime.InputCurrentLimitMA)
	if err != nil {
		return MuPiHATStatus{Enabled: true, HardwareAvailable: false, Error: err.Error(), LastUpdate: now}
	}
	temperature := telemetry.TemperatureC
	status := MuPiHATStatus{
		Enabled:                 true,
		HardwareAvailable:       true,
		LastUpdate:              now,
		BatteryVoltageMV:        telemetry.BatteryVoltageMV,
		BatteryCurrentMA:        telemetry.BatteryCurrentMA,
		BatteryPresent:          telemetry.BatteryPresent,
		Charging:                isActivelyCharging(telemetry.ChargeState),
		ExternalPower:           telemetry.ExternalPowerPresent,
		ChargerState:            telemetry.ChargeState.String(),
		InputVoltageMV:          telemetry.InputVoltageMV,
		InputCurrentMA:          telemetry.InputCurrentMA,
		TemperatureC:            &temperature,
		WatchdogTimeoutStage:    telemetry.WatchdogTimeoutStage.String(),
		WatchdogExpired:         telemetry.WatchdogExpired,
		CellCount:               telemetry.CellCount,
		ADCEnabled:              telemetry.ADCEnabled,
		MinimalSystemVoltageMV:  telemetry.MinimalSystemVoltageMV,
		ChargeVoltageLimitMV:    telemetry.ChargeVoltageLimitMV,
		ChargeCurrentLimitMA:    telemetry.ChargeCurrentLimitMA,
		InputCurrentLimitMA:     telemetry.InputCurrentLimitMA,
		BatteryDischargeSensing: telemetry.IBATDischargeSensing,
		RecoveryPerformed:       telemetry.RecoveryPerformed,
		RecoveryReason:          telemetry.RecoveryReason,

		InputCurrentTargetMA:     telemetry.InputCurrentTargetMA,
		InputCurrentRegulating:   telemetry.InputCurrentRegulating,
		InputCurrentLimitApplied: telemetry.InputCurrentLimitApplied,
		InputCurrentLimitError:   telemetry.InputCurrentLimitError,
	}
	if telemetry.BatteryPresent && a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			for _, profile := range settings.MuPiHAT.Profiles {
				if profile.Name != settings.MuPiHAT.SelectedBattery {
					continue
				}
				raw, valid := mupihat.BatteryPercent(telemetry.BatteryVoltageMV, profile.V0, profile.V25, profile.V50, profile.V75, profile.V100)
				switch {
				case !valid:
				case profile.V100 < 3000:
					// USB-C mode: no battery curve to estimate on.
					status.BatteryPercent = &raw
				case !batteryVoltagePlausible(telemetry.BatteryVoltageMV, profile.V0, profile.V100):
					// A VBAT glitch never reaches the estimate; keep showing the last value.
					if shown, ok := a.batteryEstimate.lastShown(); ok {
						status.BatteryPercent = &shown
					}
				default:
					ocv := a.batteryEstimate.update(newBatterySample(now, telemetry.BatteryVoltageMV, telemetry.BatteryCurrentMA, telemetry.ExternalPowerPresent, telemetry.IBATDischargeSensing))
					percent, _ := mupihat.BatteryPercent(int(math.Round(ocv)), profile.V0, profile.V25, profile.V50, profile.V75, profile.V100)
					percent = a.batteryEstimate.display(percent, telemetry.ExternalPowerPresent, status.Charging)
					resistance, learned := a.batteryEstimate.resistanceMOhm()
					status.BatteryPercent, status.BatteryPercentRaw = &percent, &raw
					status.BatteryOCVMV = int(math.Round(ocv))
					status.BatteryResistanceMOhm, status.BatteryResistanceLearned = int(math.Round(resistance)), learned
				}
				break
			}
		}
	}
	return status
}

// MuPiHATStatus returns the cached telemetry if it is fresh enough (see
// mupihatCacheTTL), otherwise fetches a new reading. mupihatCacheMu/Value/At
// live directly on API (see server.go), the same pattern as libraryMu.
func (a *API) MuPiHATStatus(ctx context.Context) MuPiHATStatus {
	a.mupihatCacheMu.Lock()
	defer a.mupihatCacheMu.Unlock()
	if time.Since(a.mupihatCacheAt) < mupihatCacheTTL {
		return a.mupihatCacheValue
	}
	a.mupihatCacheValue = a.fetchMuPiHATStatus(ctx)
	a.mupihatCacheAt = time.Now()
	return a.mupihatCacheValue
}

func (a *API) registerMuPiHATStatusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mupihat/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, a.MuPiHATStatus(ctx))
	})
	mux.HandleFunc("POST /api/admin/mupihat/soft-reset", func(w http.ResponseWriter, r *http.Request) {
		runtime := a.muPiHATRuntimeConfig()
		if !runtime.Enabled {
			problem(w, http.StatusConflict, errors.New("MuPiHAT is not enabled"))
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if err := a.Connectivity.MuPiHATSoftReset(ctx, runtime.ExpectedBatteryCells, runtime.InputCurrentLimitMA); err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		// Force the next status request to read fresh post-reset telemetry.
		a.invalidateMuPiHATCache()
		jsonResponse(w, http.StatusOK, map[string]bool{"reset": true})
	})
}
