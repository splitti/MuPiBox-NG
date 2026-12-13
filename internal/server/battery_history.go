package server

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"mupibox/internal/store"
)

// batterySampleFromStatus only stores fields backed by actual readings.
func batterySampleFromStatus(status MuPiHATStatus) store.BatterySample {
	sample := store.BatterySample{
		Timestamp: status.LastUpdate.UTC(), Charging: status.Charging,
		ExternalPower: status.ExternalPower, BatteryPresent: status.BatteryPresent,
		ChargerState: status.ChargerState,
	}
	if sample.Timestamp.IsZero() {
		sample.Timestamp = time.Now().UTC()
	}
	if !status.HardwareAvailable {
		return sample
	}
	if status.BatteryPresent {
		if status.BatteryPercent != nil {
			n := *status.BatteryPercent
			sample.Percent = &n
		}
		if status.BatteryVoltageMV > 0 {
			n := status.BatteryVoltageMV
			sample.VoltageMV = &n
		}
		if status.BatteryDischargeSensing || status.Charging {
			n := status.BatteryCurrentMA
			sample.CurrentMA = &n
		}
	}
	if status.TemperatureC != nil && !math.IsNaN(*status.TemperatureC) && *status.TemperatureC >= -40 && *status.TemperatureC <= 125 {
		n := *status.TemperatureC
		sample.TemperatureC = &n
	}
	return sample
}

type batterySession struct {
	Mode            string    `json:"mode"`
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	DurationMinutes int       `json:"duration_minutes"`
	Samples         int       `json:"samples"`
	PercentChange   *int      `json:"percent_change"`
	VoltageChangeMV *int      `json:"voltage_change_mv"`
	DropPerHour     *float64  `json:"drop_per_hour"`
	Complete        bool      `json:"complete"`
}

// batteryStateSummary aggregates the selected range per operating state.
type batteryStateSummary struct {
	State            string   `json:"state"` // power state or "unknown"
	Minutes          int      `json:"minutes"`
	Share            float64  `json:"share"`
	AvgDischargeMA   *int     `json:"avg_discharge_ma"`
	DropPerHour      *float64 `json:"drop_per_hour"`
	FullRuntimeHours *float64 `json:"full_runtime_hours"`
	AvgCPUPercent    *float64 `json:"avg_cpu_percent"`
}

type batteryHistoryResponse struct {
	Samples         []store.BatterySample `json:"samples"`
	Sessions        []batterySession      `json:"sessions"`
	States          []batteryStateSummary `json:"states"`
	EstimateMinutes *int                  `json:"estimate_minutes"`
	RecordCount     int                   `json:"record_count"`
	Hours           int                   `json:"hours"`
}

// Classification uses power-path state, not the sign of IBAT (discharge
// current may be unavailable when EN_IBAT is disabled).
func batteryMode(s store.BatterySample) string {
	if !s.BatteryPresent {
		return "absent"
	}
	if s.Charging {
		return "charging"
	}
	if !s.ExternalPower {
		return "discharging"
	}
	return "external"
}

func batterySessionFromSamples(samples []store.BatterySample, mode string, complete bool) batterySession {
	first, last := samples[0], samples[len(samples)-1]
	mins := int(last.Timestamp.Sub(first.Timestamp).Minutes())
	session := batterySession{Mode: mode, Start: first.Timestamp, End: last.Timestamp, DurationMinutes: mins, Samples: len(samples), Complete: complete}
	if first.Percent != nil && last.Percent != nil {
		diff := *last.Percent - *first.Percent
		session.PercentChange = &diff
		if mode == "discharging" && mins >= 10 && diff < 0 {
			rate := -float64(diff) * 60 / last.Timestamp.Sub(first.Timestamp).Minutes()
			session.DropPerHour = &rate
		}
	}
	if first.VoltageMV != nil && last.VoltageMV != nil {
		diff := *last.VoltageMV - *first.VoltageMV
		session.VoltageChangeMV = &diff
	}
	return session
}

func batterySessions(samples []store.BatterySample) []batterySession {
	out := make([]batterySession, 0)
	if len(samples) < 2 {
		return out
	}
	// A missing observation for >3m breaks a session. Never bridge reboots or
	// an unavailable system-agent as if battery measurements were continuous.
	start := 0
	for i := 1; i <= len(samples); i++ {
		boundary := i == len(samples)
		if !boundary {
			boundary = batteryMode(samples[i]) != batteryMode(samples[i-1]) ||
				samples[i].Timestamp.Sub(samples[i-1].Timestamp) > 3*time.Minute
		}
		if !boundary {
			continue
		}
		if i-start >= 2 {
			mode := batteryMode(samples[start])
			if mode == "charging" || mode == "discharging" {
				completed := i < len(samples) && samples[i].Timestamp.Sub(samples[i-1].Timestamp) <= 3*time.Minute && batteryMode(samples[i]) != mode
				out = append(out, batterySessionFromSamples(samples[start:i], mode, completed))
			}
		}
		start = i
	}
	return out
}

// Only estimate remaining time from a fresh, continuous >=20-minute
// discharge session with >=2 percentage points of observed decline.
func batteryRuntimeEstimate(samples []store.BatterySample, sessions []batterySession, now time.Time) *int {
	if len(samples) == 0 || len(sessions) == 0 {
		return nil
	}
	last := samples[len(samples)-1]
	if batteryMode(last) != "discharging" || last.Percent == nil || *last.Percent <= 0 || now.Sub(last.Timestamp) > 3*time.Minute {
		return nil
	}
	session := sessions[len(sessions)-1]
	if session.Mode != "discharging" || session.Complete || session.DurationMinutes < 20 ||
		session.PercentChange == nil || *session.PercentChange > -2 || session.DropPerHour == nil || *session.DropPerHour <= 0 {
		return nil
	}
	estimate := int(math.Round(float64(*last.Percent) / *session.DropPerHour * 60))
	if estimate <= 0 || estimate > 72*60 {
		return nil
	}
	return &estimate
}

func batterySampleState(s store.BatterySample) string {
	if s.PowerState == "" {
		return "unknown"
	}
	return s.PowerState
}

// batteryStateSummaries needs at least 30 minutes of continuous discharge in a
// state before it reports a drop rate; whole-percent steps are too coarse for
// shorter stretches.
func batteryStateSummaries(samples []store.BatterySample) []batteryStateSummary {
	type acc struct {
		minutes                int
		currentSum, currentN   int
		cpuSum                 float64
		cpuN                   int
		dropPercent, dropMinut float64
	}
	accs := map[string]*acc{}
	get := func(state string) *acc {
		if accs[state] == nil {
			accs[state] = &acc{}
		}
		return accs[state]
	}
	for i, sample := range samples {
		state := batterySampleState(sample)
		a := get(state)
		a.minutes++
		if sample.CPUPercent != nil {
			a.cpuSum += *sample.CPUPercent
			a.cpuN++
		}
		if batteryMode(sample) == "discharging" && sample.CurrentMA != nil && *sample.CurrentMA < 0 {
			a.currentSum += -*sample.CurrentMA
			a.currentN++
		}
		if i == 0 {
			continue
		}
		prev := samples[i-1]
		gap := sample.Timestamp.Sub(prev.Timestamp)
		if batterySampleState(prev) != state || gap <= 0 || gap > 3*time.Minute ||
			batteryMode(prev) != "discharging" || batteryMode(sample) != "discharging" ||
			prev.Percent == nil || sample.Percent == nil {
			continue
		}
		a.dropPercent += float64(*prev.Percent - *sample.Percent)
		a.dropMinut += gap.Minutes()
	}
	total := len(samples)
	out := make([]batteryStateSummary, 0, len(accs))
	for _, state := range append(append([]string{}, powerStateOrder...), "unknown") {
		a := accs[state]
		if a == nil || a.minutes == 0 {
			continue
		}
		summary := batteryStateSummary{State: state, Minutes: a.minutes, Share: math.Round(float64(a.minutes)/float64(total)*1000) / 1000}
		if a.currentN > 0 {
			avg := int(math.Round(float64(a.currentSum) / float64(a.currentN)))
			summary.AvgDischargeMA = &avg
		}
		if a.cpuN > 0 {
			avg := math.Round(a.cpuSum/float64(a.cpuN)*10) / 10
			summary.AvgCPUPercent = &avg
		}
		if a.dropMinut >= 30 && a.dropPercent > 0 {
			rate := math.Round(a.dropPercent*60/a.dropMinut*10) / 10
			if rate > 0 {
				summary.DropPerHour = &rate
				hours := math.Round(100/rate*10) / 10
				summary.FullRuntimeHours = &hours
			}
		}
		out = append(out, summary)
	}
	return out
}

func downsampleBattery(samples []store.BatterySample, interval time.Duration) []store.BatterySample {
	if len(samples) <= 2 {
		return samples
	}
	out := make([]store.BatterySample, 0, len(samples))
	out = append(out, samples[0])
	lastBucket := samples[0].Timestamp.Unix() / int64(interval.Seconds())
	for i := 1; i < len(samples)-1; i++ {
		bucket := samples[i].Timestamp.Unix() / int64(interval.Seconds())
		prior := samples[i-1]
		// Always preserve mode changes and gap boundaries.
		edge := batteryMode(samples[i]) != batteryMode(prior) ||
			samples[i].PowerState != prior.PowerState ||
			samples[i].Timestamp.Sub(prior.Timestamp) > 3*time.Minute
		if bucket != lastBucket || edge {
			out = append(out, samples[i])
			lastBucket = bucket
		}
	}
	out = append(out, samples[len(samples)-1])
	return out
}

func (a *API) registerBatteryHistoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mupihat/history", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("history store unavailable"))
			return
		}
		hours := 24
		if q := r.URL.Query().Get("hours"); q != "" {
			parsed, err := strconv.Atoi(q)
			if err != nil || (parsed != 24 && parsed != 168) {
				problem(w, http.StatusBadRequest, errors.New("hours must be 24 or 168"))
				return
			}
			hours = parsed
		}
		now := time.Now().UTC()
		samples, err := a.Store.BatterySamplesSince(now.Add(-time.Duration(hours) * time.Hour))
		if err != nil {
			problem(w, http.StatusServiceUnavailable, errors.New("battery history unavailable"))
			return
		}
		sessions := batterySessions(samples)
		estimate := batteryRuntimeEstimate(samples, sessions, now)
		// Most recent 20 charge/discharge sessions, reverse chronological.
		if len(sessions) > 20 {
			sessions = sessions[len(sessions)-20:]
		}
		for i, j := 0, len(sessions)-1; i < j; i, j = i+1, j-1 {
			sessions[i], sessions[j] = sessions[j], sessions[i]
		}
		interval := time.Minute
		if hours == 168 {
			interval = 5 * time.Minute
		}
		jsonResponse(w, http.StatusOK, batteryHistoryResponse{
			Hours: hours, Samples: downsampleBattery(samples, interval),
			RecordCount: len(samples), Sessions: sessions, EstimateMinutes: estimate,
			States: batteryStateSummaries(samples),
		})
	})
}
