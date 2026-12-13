package store

import (
	"database/sql"
	"errors"
	"math"
	"time"
)

// BatterySample is one validated MuPiHAT observation. Unknown values stay nil;
// timestamps are stored as Unix seconds (UTC), never local wall-clock strings.
type BatterySample struct {
	Timestamp      time.Time `json:"timestamp"`
	Percent        *int      `json:"percent"`
	VoltageMV      *int      `json:"voltage_mv"`
	CurrentMA      *int      `json:"current_ma"`
	TemperatureC   *float64  `json:"temperature_c"`
	Charging       bool      `json:"charging"`
	ExternalPower  bool      `json:"external_power"`
	BatteryPresent bool      `json:"battery_present"`
	ChargerState   string    `json:"charger_state"`
	// PowerState is the operating state that dominated this minute
	// (standby, display_off, idle, playing, in_use); empty = unknown.
	PowerState string `json:"power_state,omitempty"`
	// CPUPercent is the average CPU load since the previous sample.
	CPUPercent *float64 `json:"cpu_percent"`
}

// Battery history is deliberately small: one sample/minute, 8-day retention.
// At most about 11,520 rows survive; older observations are pruned hourly.
const BatteryRetention = 8 * 24 * time.Hour

func (s *Store) RecordBatterySample(sample BatterySample) error {
	if sample.Timestamp.IsZero() {
		return errors.New("battery sample has no timestamp")
	}
	if sample.Percent != nil && (*sample.Percent < 0 || *sample.Percent > 100) {
		return errors.New("battery percent out of range")
	}
	if sample.VoltageMV != nil && (*sample.VoltageMV < 0 || *sample.VoltageMV > 30000) {
		return errors.New("battery voltage out of range")
	}
	if sample.TemperatureC != nil && (math.IsNaN(*sample.TemperatureC) || math.IsInf(*sample.TemperatureC, 0)) {
		return errors.New("battery temperature is not finite")
	}
	if sample.CPUPercent != nil && (math.IsNaN(*sample.CPUPercent) || *sample.CPUPercent < 0 || *sample.CPUPercent > 100) {
		return errors.New("cpu percent out of range")
	}
	var powerState any
	if sample.PowerState != "" {
		powerState = sample.PowerState
	}
	// One write for a minute even when different consumers race to sample.
	_, err := s.execQuiet(`INSERT INTO battery_samples
 (timestamp,percent,voltage_mv,current_ma,temperature_c,charging,external_power,battery_present,charger_state,power_state,cpu_percent)
 VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(timestamp) DO NOTHING`,
		sample.Timestamp.UTC().Truncate(time.Minute).Unix(), sample.Percent, sample.VoltageMV, sample.CurrentMA,
		sample.TemperatureC, sample.Charging, sample.ExternalPower, sample.BatteryPresent, sample.ChargerState,
		powerState, sample.CPUPercent)
	if err != nil {
		return err
	}
	// Prune on the first sample after startup, then at most hourly. This also
	// handles short boot sessions that never happen to run at minute zero.
	s.batteryPruneMu.Lock()
	defer s.batteryPruneMu.Unlock()
	if s.lastBatteryPrune.IsZero() || sample.Timestamp.Sub(s.lastBatteryPrune) >= time.Hour || sample.Timestamp.Before(s.lastBatteryPrune) {
		if _, err := s.execQuiet(`DELETE FROM battery_samples WHERE timestamp < ?`, sample.Timestamp.Add(-BatteryRetention).Unix()); err != nil {
			return err
		}
		s.lastBatteryPrune = sample.Timestamp
	}
	return nil
}

func (s *Store) BatterySamplesSince(since time.Time) ([]BatterySample, error) {
	rows, err := s.db.Query(`SELECT timestamp,percent,voltage_mv,current_ma,temperature_c,charging,external_power,battery_present,charger_state,power_state,cpu_percent
 FROM battery_samples WHERE timestamp >= ? ORDER BY timestamp ASC LIMIT 12000`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := make([]BatterySample, 0, 1600)
	for rows.Next() {
		var b BatterySample
		var ts int64
		var percent, voltage, current sql.NullInt64
		var temperature, cpu sql.NullFloat64
		var powerState sql.NullString
		if err := rows.Scan(&ts, &percent, &voltage, &current, &temperature, &b.Charging, &b.ExternalPower, &b.BatteryPresent, &b.ChargerState, &powerState, &cpu); err != nil {
			return nil, err
		}
		if ts <= 0 {
			continue
		}
		b.Timestamp = time.Unix(ts, 0).UTC()
		if percent.Valid && percent.Int64 >= 0 && percent.Int64 <= 100 {
			n := int(percent.Int64)
			b.Percent = &n
		}
		if voltage.Valid && voltage.Int64 >= 0 && voltage.Int64 <= 30000 {
			n := int(voltage.Int64)
			b.VoltageMV = &n
		}
		if current.Valid && current.Int64 >= -30000 && current.Int64 <= 30000 {
			n := int(current.Int64)
			b.CurrentMA = &n
		}
		if temperature.Valid && !math.IsNaN(temperature.Float64) && !math.IsInf(temperature.Float64, 0) {
			n := temperature.Float64
			b.TemperatureC = &n
		}
		if powerState.Valid {
			b.PowerState = powerState.String
		}
		if cpu.Valid && cpu.Float64 >= 0 && cpu.Float64 <= 100 {
			n := cpu.Float64
			b.CPUPercent = &n
		}
		samples = append(samples, b)
	}
	return samples, rows.Err()
}
