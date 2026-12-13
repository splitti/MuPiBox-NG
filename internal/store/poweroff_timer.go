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
	return value, nil
}

func (s *Store) SavePoweroffTimer(value PoweroffTimerState) error {
	value.EndsAt = strings.TrimSpace(value.EndsAt)
	return s.saveStructSetting(poweroffTimerSettingKey, value)
}
