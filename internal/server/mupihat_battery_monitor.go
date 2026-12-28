package server

import (
	"context"
	"log"
	"time"

	"mupibox/internal/store"
)

const (
	mupihatBatteryMonitorInterval = 15 * time.Second
	mupihatShutdownConfirmSamples = 3
	// A fixed two-percentage-point recovery band prevents a noisy voltage/SoC
	// estimate from repeatedly arming/disarming warnings and shutdown around
	// the configured thresholds. The UI's critical-battery image uses the
	// same +2% recovery principle.
	mupihatBatteryHysteresisPercent = 2
)

// policyPercent is the percentage warnings and shutdowns act on: the
// load-compensated estimate, but 0 once even the loaded terminal voltage
// reached the profile's empty point -- the compensation must never keep a
// truly empty pack running into a brownout.
func policyPercent(status MuPiHATStatus) int {
	if status.BatteryPercentRaw != nil && *status.BatteryPercentRaw == 0 {
		return 0
	}
	return *status.BatteryPercent
}

type batteryMonitorState struct {
	lastWarning       time.Time
	warningActive     bool
	shutdownSamples   int
	shutdownScheduled bool
	standbySamples    int
}

// standbyShutdownThreshold never undercuts the regular critical-battery
// shutdown, which standby replaces while the box sleeps.
func standbyShutdownThreshold(settings store.BoxSettings) int {
	threshold := settings.Power.StandbyBatteryShutdownPercent
	if settings.MuPiHAT.BatteryAutoShutdownEnabled && settings.MuPiHAT.BatteryShutdownPercent > threshold {
		threshold = settings.MuPiHAT.BatteryShutdownPercent
	}
	return threshold
}

// standbyBatteryLow counts confirmed samples at or below the standby
// threshold while the box sleeps on battery.
func standbyBatteryLow(state *batteryMonitorState, status MuPiHATStatus, threshold int) bool {
	if !status.HardwareAvailable || !status.BatteryPresent || status.BatteryPercent == nil || status.ExternalPower || status.Charging {
		state.standbySamples = 0
		return false
	}
	if policyPercent(status) > threshold {
		state.standbySamples = 0
		return false
	}
	state.standbySamples++
	return state.standbySamples >= mupihatShutdownConfirmSamples
}

type batteryPolicyDecision struct {
	playWarning      bool
	schedulePoweroff bool
}

func evaluateBatteryPolicy(state *batteryMonitorState, settings store.MuPiHATSettings, status MuPiHATStatus, now time.Time) batteryPolicyDecision {
	decision := batteryPolicyDecision{}
	if state == nil {
		return decision
	}
	// Unknown/unavailable telemetry can never trigger a shutdown. External
	// power or active charging ends any battery-only warning/critical episode.
	if !status.HardwareAvailable || !status.BatteryPresent || status.BatteryPercent == nil || status.ExternalPower || status.Charging {
		*state = batteryMonitorState{}
		return decision
	}

	percent := policyPercent(status)
	warningRecover := settings.BatteryWarningPercent + mupihatBatteryHysteresisPercent
	if warningRecover > 100 {
		warningRecover = 100
	}
	if percent <= settings.BatteryWarningPercent {
		state.warningActive = true
		if settings.BatteryWarningEnabled {
			interval := time.Duration(settings.BatteryWarningIntervalMinutes) * time.Minute
			if state.lastWarning.IsZero() || now.Sub(state.lastWarning) >= interval {
				decision.playWarning = true
				state.lastWarning = now
			}
		}
	} else if percent > warningRecover {
		state.warningActive = false
		state.lastWarning = time.Time{}
	}

	if !settings.BatteryAutoShutdownEnabled {
		state.shutdownSamples = 0
		return decision
	}
	shutdownRecover := settings.BatteryShutdownPercent + mupihatBatteryHysteresisPercent
	if shutdownRecover > 100 {
		shutdownRecover = 100
	}
	if percent <= settings.BatteryShutdownPercent {
		if !state.shutdownScheduled {
			state.shutdownSamples++
			if state.shutdownSamples >= mupihatShutdownConfirmSamples {
				decision.schedulePoweroff = true
			}
		}
	} else if percent > shutdownRecover {
		state.shutdownSamples = 0
	}
	return decision
}

func (a *API) StartMuPiHATBatteryMonitor(ctx context.Context) {
	go func() {
		state := batteryMonitorState{}
		var lastHistoryMinute int64
		ticker := time.NewTicker(mupihatBatteryMonitorInterval)
		defer ticker.Stop()

		evaluate := func() {
			if a.Store == nil {
				return
			}
			settings, ok, err := a.Store.LoadBoxSettings()
			if err != nil || !ok || !settings.MuPiHAT.Enabled || settings.MuPiHAT.SelectedBattery == "USB-C mode (no battery)" {
				state = batteryMonitorState{}
				return
			}

			readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			status := a.MuPiHATStatus(readCtx)
			cancel()
			now := time.Now()
			a.powerState.observe(a.currentPowerState())
			if status.HardwareAvailable && now.Unix()/60 != lastHistoryMinute {
				sample := batterySampleFromStatus(status)
				sample.PowerState = a.powerState.takeDominant()
				cpuTotal, cpuIdle, cpuOK := readCPUCounters()
				sample.CPUPercent = a.powerState.takeCPUPercent(now, cpuTotal, cpuIdle, cpuOK)
				if err := a.Store.RecordBatterySample(sample); err != nil {
					log.Printf("MuPiHAT history: store sample: %v", err)
				} else {
					lastHistoryMinute = now.Unix() / 60
				}
			}
			if settings.Power.StandbyEnabled && a.StandbyActive() && !state.shutdownScheduled {
				if standbyBatteryLow(&state, status, standbyShutdownThreshold(settings)) {
					if err := a.standbyBatteryShutdown(policyPercent(status)); err != nil {
						log.Printf("standby: battery shutdown failed: %v", err)
						state.standbySamples = 0
					} else {
						state.shutdownScheduled = true
					}
				}
				return
			}
			state.standbySamples = 0
			decision := evaluateBatteryPolicy(&state, settings.MuPiHAT, status, now)
			if decision.playWarning {
				if err := a.PlayConfiguredSystemSound("battery"); err != nil {
					log.Printf("MuPiHAT low-battery warning sound failed: %v", err)
				}
				// Spoken as well, if a parent wants that; after the sound.
				time.AfterFunc(5*time.Second, func() { a.announce("battery") })
			}
			if !decision.schedulePoweroff || state.shutdownScheduled {
				return
			}
			percent := policyPercent(status)
			if a.Connectivity == nil {
				log.Printf("MuPiHAT critical battery at %d%% but system agent is unavailable", percent)
				state.shutdownSamples = 0
				return
			}

			// Hold the orderly poweroff until the configured shutdown sound has
			// finished. Failure remains non-fatal because battery protection wins.
			if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
				log.Printf("MuPiHAT critical-battery shutdown sound failed: %v", err)
			}
			powerCtx, powerCancel := context.WithTimeout(context.Background(), 8*time.Second)
			err = a.schedulePowerWithReason(powerCtx, "poweroff", "battery")
			powerCancel()
			if err != nil {
				a.resetShutdownSoundGuard()
				log.Printf("MuPiHAT critical-battery poweroff scheduling failed: %v", err)
				state.shutdownSamples = 0
				return
			}
			state.shutdownScheduled = true
			log.Printf("MuPiHAT critical battery: scheduled safe shutdown at %d%% after %d confirmed samples", percent, mupihatShutdownConfirmSamples)
		}

		evaluate()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				evaluate()
			}
		}
	}()
}
