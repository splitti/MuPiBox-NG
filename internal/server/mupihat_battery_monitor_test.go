package server

import (
	"testing"
	"time"

	"mupibox/internal/store"
)

func batteryPolicySettings() store.MuPiHATSettings {
	return store.MuPiHATSettings{
		BatteryWarningEnabled:         true,
		BatteryWarningPercent:         20,
		BatteryWarningIntervalMinutes: 5,
		BatteryAutoShutdownEnabled:    true,
		BatteryShutdownPercent:        5,
	}
}

func batteryPolicyStatus(percent *int, external, charging bool) MuPiHATStatus {
	return MuPiHATStatus{
		HardwareAvailable: true,
		BatteryPresent:    percent != nil,
		BatteryPercent:    percent,
		ExternalPower:     external,
		Charging:          charging,
	}
}

func intPtr(v int) *int { return &v }

func TestPhase25UnknownTelemetryNeverSchedulesShutdown(t *testing.T) {
	state := batteryMonitorState{shutdownSamples: 2, warningActive: true, lastWarning: time.Now()}
	decision := evaluateBatteryPolicy(&state, batteryPolicySettings(), MuPiHATStatus{HardwareAvailable: false}, time.Now())
	if decision.playWarning || decision.schedulePoweroff {
		t.Fatalf("unknown telemetry produced an action: %#v", decision)
	}
	if state.shutdownSamples != 0 || state.warningActive || !state.lastWarning.IsZero() {
		t.Fatalf("unknown telemetry must clear armed battery-only state: %#v", state)
	}
}

func TestPhase25ExternalPowerAndChargingDisarmBatteryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		external bool
		charging bool
	}{
		{name: "external-power", external: true},
		{name: "charging", charging: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := batteryMonitorState{shutdownSamples: 2, warningActive: true, lastWarning: time.Now()}
			decision := evaluateBatteryPolicy(&state, batteryPolicySettings(), batteryPolicyStatus(intPtr(3), tc.external, tc.charging), time.Now())
			if decision.playWarning || decision.schedulePoweroff {
				t.Fatalf("powered state produced an action: %#v", decision)
			}
			if state != (batteryMonitorState{}) {
				t.Fatalf("powered state did not fully disarm policy: %#v", state)
			}
		})
	}
}

func TestPhase25WarningRepeatAndHysteresis(t *testing.T) {
	settings := batteryPolicySettings()
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	state := batteryMonitorState{}

	first := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(20), false, false), now)
	if !first.playWarning {
		t.Fatal("first low-battery threshold crossing did not warn")
	}
	if state.lastWarning != now || !state.warningActive {
		t.Fatalf("warning state not armed: %#v", state)
	}

	tooSoon := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(19), false, false), now.Add(4*time.Minute))
	if tooSoon.playWarning {
		t.Fatal("warning repeated before configured interval")
	}

	repeat := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(18), false, false), now.Add(5*time.Minute))
	if !repeat.playWarning {
		t.Fatal("warning did not repeat after configured interval")
	}

	// 21% sits inside the 20% + 2% recovery band and must not re-arm the
	// warning as a fresh episode.
	_ = evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(21), false, false), now.Add(6*time.Minute))
	if state.lastWarning.IsZero() || !state.warningActive {
		t.Fatalf("warning hysteresis was lost inside recovery band: %#v", state)
	}

	_ = evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(23), false, false), now.Add(7*time.Minute))
	if !state.lastWarning.IsZero() || state.warningActive {
		t.Fatalf("warning did not clear above hysteresis recovery: %#v", state)
	}
}

func TestPhase25CriticalShutdownNeedsConfirmedSamplesAndHysteresis(t *testing.T) {
	settings := batteryPolicySettings()
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	state := batteryMonitorState{}

	for i := 1; i <= 2; i++ {
		decision := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(5), false, false), now.Add(time.Duration(i)*time.Second))
		if decision.schedulePoweroff {
			t.Fatalf("shutdown triggered after only %d confirmed samples", i)
		}
	}
	if state.shutdownSamples != 2 {
		t.Fatalf("shutdown samples=%d", state.shutdownSamples)
	}

	// 6% is above the trip point but still inside the +2% hysteresis band:
	// do not count it, but also do not throw away the two confirmed samples.
	band := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(6), false, false), now.Add(3*time.Second))
	if band.schedulePoweroff || state.shutdownSamples != 2 {
		t.Fatalf("critical hysteresis band changed confirmation state: decision=%#v state=%#v", band, state)
	}

	third := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(5), false, false), now.Add(4*time.Second))
	if !third.schedulePoweroff || state.shutdownSamples != 3 {
		t.Fatalf("third confirmed critical sample did not request shutdown: decision=%#v state=%#v", third, state)
	}

	state = batteryMonitorState{shutdownSamples: 2}
	_ = evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(8), false, false), now.Add(5*time.Second))
	if state.shutdownSamples != 0 {
		t.Fatalf("critical state did not clear above 7%% recovery point: %#v", state)
	}
}

func TestPhase25DisabledAutoShutdownNeverArms(t *testing.T) {
	settings := batteryPolicySettings()
	settings.BatteryAutoShutdownEnabled = false
	state := batteryMonitorState{shutdownSamples: 2}
	decision := evaluateBatteryPolicy(&state, settings, batteryPolicyStatus(intPtr(1), false, false), time.Now())
	if decision.schedulePoweroff || state.shutdownSamples != 0 {
		t.Fatalf("disabled automatic shutdown still armed: decision=%#v state=%#v", decision, state)
	}
}
