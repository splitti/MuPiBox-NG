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

// storedPoweroffTimer is the stored form. BootRevision names the timer
// revision the boot binding was written for. Earlier versions keep the
// fields they do not know when they save, so after a downgrade they would
// leave the binding of an older timer next to a timer they set themselves;
// a binding whose revision does not match is dropped on load.
type storedPoweroffTimer struct {
	PoweroffTimerState
	BootRevision string `json:"boot_revision,omitempty"`
}

func (s *Store) LoadPoweroffTimer() (PoweroffTimerState, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", poweroffTimerSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return PoweroffTimerState{}, nil
	}
	if err != nil {
		return PoweroffTimerState{}, err
	}
	var stored storedPoweroffTimer
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return PoweroffTimerState{}, fmt.Errorf("decode poweroff timer: %w", err)
	}
	value := stored.PoweroffTimerState
	value.EndsAt = strings.TrimSpace(value.EndsAt)
	value.BootID = strings.TrimSpace(value.BootID)
	if stored.BootRevision != value.Revision {
		// Not this timer's binding: the timer counts as unbound and never runs.
		value.BootID, value.BootClockEndNs = "", 0
	}
	return value, nil
}

func (s *Store) SavePoweroffTimer(value PoweroffTimerState) error {
	value.EndsAt = strings.TrimSpace(value.EndsAt)
	value.BootID = strings.TrimSpace(value.BootID)
	stored := storedPoweroffTimer{PoweroffTimerState: value}
	if value.BootID != "" {
		stored.BootRevision = value.Revision
	}
	return s.saveStructSetting(poweroffTimerSettingKey, stored)
}
