package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// PoweroffTimerState is separate from parental control and shuts down the box.
type PoweroffTimerState struct {
	EndsAt   string `json:"ends_at,omitempty"`
	Revision string `json:"revision,omitempty"`
	// BootID is the kernel boot ID of the boot the timer was set in.
	// Restarting the box ends the timer; a restart of only the backend keeps
	// it. Entries written before this field existed have none and are never
	// executed. Older versions ignore the field when reading.
	BootID string `json:"boot_id,omitempty"`
	// BootClockEndNs is the deadline on the boot's monotonic clock
	// (CLOCK_BOOTTIME, nanoseconds since this boot). The countdown runs on
	// it, so setting the wall clock (the first NTP sync on a Pi without
	// RTC) neither shortens nor extends the timer. EndsAt stays the
	// wall-clock deadline HA displays. Only meaningful together with
	// BootID: the clock starts again at every boot.
	BootClockEndNs int64 `json:"boot_clock_end_ns,omitempty"`
}

const poweroffTimerSettingKey = "home_assistant.poweroff_timer"

func (s *Store) LoadPoweroffTimer() (PoweroffTimerState, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", poweroffTimerSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return PoweroffTimerState{}, nil
	}
	if err != nil {
		return PoweroffTimerState{}, err
	}
	var value PoweroffTimerState
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return PoweroffTimerState{}, fmt.Errorf("decode poweroff timer: %w", err)
	}
	value.EndsAt = strings.TrimSpace(value.EndsAt)
	value.BootID = strings.TrimSpace(value.BootID)
	return value, nil
}

func (s *Store) SavePoweroffTimer(value PoweroffTimerState) error {
	value.EndsAt = strings.TrimSpace(value.EndsAt)
	value.BootID = strings.TrimSpace(value.BootID)
	return s.saveStructSetting(poweroffTimerSettingKey, value)
}
