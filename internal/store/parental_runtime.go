package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const parentalRuntimeSettingKey = "parental.runtime"

type ParentalRuntimeState struct {
	TouchProfileSwitch    string                     `json:"touch_profile_switch,omitempty"`
	Tiles                 map[string]TileBudget      `json:"tiles,omitempty"`
	Photos                PhotoBudget                `json:"photos,omitempty"`
	ActiveProfile         string                     `json:"active_profile,omitempty"`
	Profiles              map[string]ParentalProfile `json:"profiles,omitempty"`
	QuietNow              bool                       `json:"quiet_now"`
	QuietUntil            string                     `json:"quiet_until,omitempty"`
	AllowUntil            string                     `json:"allow_until,omitempty"`
	SleepTimerEndsAt      string                     `json:"sleep_timer_ends_at,omitempty"`
	SleepReleaseAt        string                     `json:"sleep_release_at,omitempty"`
	DailyExtensionMinutes map[string]int             `json:"daily_extension_minutes,omitempty"`
	ListeningSeconds      map[string]int64           `json:"listening_seconds,omitempty"`
	GameSeconds           map[string]int64           `json:"game_seconds,omitempty"`
	GameExtensionMinutes  map[string]int             `json:"game_extension_minutes,omitempty"`
}

func NormalizeParentalRuntime(v ParentalRuntimeState) ParentalRuntimeState {
	if v.Tiles == nil {
		v.Tiles = map[string]TileBudget{}
	}
	if v.Photos.Limits == nil || v.Photos.Seconds == nil || v.Photos.Extensions == nil || v.Photos.Free == nil {
		v.Photos = v.Photos.Clone()
	}
	if v.Profiles == nil {
		v.Profiles = map[string]ParentalProfile{}
	}
	for id, p := range v.Profiles {
		v.Profiles[id] = NormalizeParentalProfile(p)
	}
	v.QuietUntil = strings.TrimSpace(v.QuietUntil)
	v.AllowUntil = strings.TrimSpace(v.AllowUntil)
	v.SleepTimerEndsAt = strings.TrimSpace(v.SleepTimerEndsAt)
	v.SleepReleaseAt = strings.TrimSpace(v.SleepReleaseAt)
	if v.SleepTimerEndsAt == "" {
		v.SleepReleaseAt = ""
	}
	if v.DailyExtensionMinutes == nil {
		v.DailyExtensionMinutes = map[string]int{}
	}
	if v.ListeningSeconds == nil {
		v.ListeningSeconds = map[string]int64{}
	}
	if v.GameSeconds == nil {
		v.GameSeconds = map[string]int64{}
	}
	if v.GameExtensionMinutes == nil {
		v.GameExtensionMinutes = map[string]int{}
	}
	for day, seconds := range v.GameSeconds {
		if strings.TrimSpace(day) == "" || seconds < 0 {
			delete(v.GameSeconds, day)
		}
	}
	for day, minutes := range v.GameExtensionMinutes {
		if strings.TrimSpace(day) == "" || minutes <= 0 {
			delete(v.GameExtensionMinutes, day)
		}
	}
	for day, minutes := range v.DailyExtensionMinutes {
		if strings.TrimSpace(day) == "" || minutes <= 0 {
			delete(v.DailyExtensionMinutes, day)
		}
	}
	for day, seconds := range v.ListeningSeconds {
		if strings.TrimSpace(day) == "" || seconds < 0 {
			delete(v.ListeningSeconds, day)
		}
	}
	return v
}

func (s *Store) LoadParentalRuntime() (ParentalRuntimeState, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, parentalRuntimeSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return NormalizeParentalRuntime(ParentalRuntimeState{}), nil
	}
	if err != nil {
		return ParentalRuntimeState{}, err
	}
	var value ParentalRuntimeState
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return ParentalRuntimeState{}, fmt.Errorf("decode parental runtime: %w", err)
	}
	return NormalizeParentalRuntime(value), nil
}

func (s *Store) SaveParentalRuntime(value ParentalRuntimeState) error {
	value = NormalizeParentalRuntime(value)
	return s.saveStructSetting(parentalRuntimeSettingKey, value)
}

func TrimParentalRuntime(value ParentalRuntimeState, keepFrom string) ParentalRuntimeState {
	value = NormalizeParentalRuntime(value)
	value.Photos = value.Photos.Trim(keepFrom)
	for id, p := range value.Profiles {
		value.Profiles[id] = p.Trim(keepFrom)
	}
	for day := range value.DailyExtensionMinutes {
		if day < keepFrom {
			delete(value.DailyExtensionMinutes, day)
		}
	}
	for day := range value.GameSeconds {
		if day < keepFrom {
			delete(value.GameSeconds, day)
		}
	}
	for day := range value.GameExtensionMinutes {
		if day < keepFrom {
			delete(value.GameExtensionMinutes, day)
		}
	}
	for day := range value.ListeningSeconds {
		if day < keepFrom {
			delete(value.ListeningSeconds, day)
		}
	}
	return value
}

func ParentalRuntimeDays(value ParentalRuntimeState) []string {
	value = NormalizeParentalRuntime(value)
	days := make([]string, 0, len(value.ListeningSeconds))
	for day := range value.ListeningSeconds {
		days = append(days, day)
	}
	sort.Strings(days)
	return days
}
