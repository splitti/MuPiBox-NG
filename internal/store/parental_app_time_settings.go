package store

import (
	"encoding/json"
	"fmt"
	"time"
)

// SetGameLimitWeekday updates only one known key in the stored JSON document.
// A full load/save of BoxSettings here would risk overwriting unrelated settings.
// The single SQLite transaction serializes concurrent weekday edits; unknown
// fields and the remaining parental policy are preserved verbatim as JSON values.
func (s *Store) SetGameLimitWeekday(day string, minutes int) error {
	return s.setParentalLimitWeekday("game_limits_minutes", day, minutes)
}
func (s *Store) SetListeningLimitWeekday(day string, minutes int) error {
	return s.setParentalLimitWeekday("daily_limits_minutes", day, minutes)
}
func (s *Store) setParentalLimitWeekday(field, day string, minutes int) error {
	if !ValidParentalWeekdays[day] || minutes < 0 || minutes > 1440 {
		return fmt.Errorf("invalid app time weekday or minutes")
	}
	patch, err := json.Marshal(map[string]any{"parental_control": map[string]any{field: map[string]int{day: minutes}}})
	if err != nil {
		return err
	}
	s.invalidateBoxSettingsCache()
	defer s.invalidateBoxSettingsCache()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRow(`SELECT value FROM settings WHERE key='box.settings'`).Scan(&raw); err != nil {
		return err
	}
	var cfg BoxSettings
	if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
		return fmt.Errorf("invalid stored box settings: %w", err)
	}
	if (field == "game_limits_minutes" && cfg.ParentalControl.GameLimitsMinutes[day] == minutes) || (field == "daily_limits_minutes" && cfg.ParentalControl.DailyLimitsMinutes[day] == minutes) {
		return nil
	}
	if _, err = tx.Exec(`UPDATE settings SET value=json_patch(value, ?), updated_at=? WHERE key='box.settings'`, string(patch), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit()
}
