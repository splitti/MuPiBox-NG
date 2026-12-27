package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"mupibox/internal/timers"
)

// Alarms have their own keys: older versions neither read nor rewrite them.
const (
	alarmsSettingKey     = "timers.alarms"
	alarmStateSettingKey = "timers.alarm_state"
)

func (s *Store) loadJSONSetting(key string, into any) error {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(raw), into); err != nil {
		return fmt.Errorf("decode %s: %w", key, err)
	}
	return nil
}

const clockSetBootSettingKey = "timers.clock_set_boot"

// LoadClockSetBoot names the boot in which the clock was known to be set.
func (s *Store) LoadClockSetBoot() (string, error) {
	boot := ""
	err := s.loadJSONSetting(clockSetBootSettingKey, &boot)
	return boot, err
}

func (s *Store) SaveClockSetBoot(boot string) error {
	return s.saveStructSetting(clockSetBootSettingKey, boot)
}

const alarmTouchSettingKey = "timers.alarm_touch"

// LoadAlarmTouch: may alarms be set on the display (with the sleep timer PIN).
func (s *Store) LoadAlarmTouch() (bool, error) {
	allowed := false
	err := s.loadJSONSetting(alarmTouchSettingKey, &allowed)
	return allowed, err
}

func (s *Store) SaveAlarmTouch(allowed bool) error {
	return s.saveStructSetting(alarmTouchSettingKey, allowed)
}

func (s *Store) LoadAlarms() ([]timers.Alarm, error) {
	list := []timers.Alarm{}
	if err := s.loadJSONSetting(alarmsSettingKey, &list); err != nil {
		return nil, err
	}
	return list, timers.ValidateAlarms(list)
}

func (s *Store) SaveAlarms(list []timers.Alarm) error {
	if err := timers.ValidateAlarms(list); err != nil {
		return err
	}
	return s.saveStructSetting(alarmsSettingKey, list)
}

func (s *Store) LoadAlarmState() (timers.AlarmState, error) {
	var state timers.AlarmState
	err := s.loadJSONSetting(alarmStateSettingKey, &state)
	return state, err
}

func (s *Store) SaveAlarmState(state timers.AlarmState) error {
	return s.saveStructSetting(alarmStateSettingKey, state)
}
