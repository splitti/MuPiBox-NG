package store

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

const pluginTimerSettingKey = "community.timers.v1"

var timerAppID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

type CommunityTimer struct {
	AppID     string    `json:"app_id"`
	Profile   string    `json:"profile"`
	Slot      int       `json:"slot"`
	Version   string    `json:"version"`
	DueAt     time.Time `json:"due_at"`
	Delivered bool      `json:"delivered"`
}

func validateCommunityTimers(rows []CommunityTimer) error {
	if len(rows) > 64 {
		return errors.New("too many community timers")
	}
	seen := map[struct {
		App, Profile string
		Slot         int
	}]bool{}
	for _, r := range rows {
		k := struct {
			App, Profile string
			Slot         int
		}{r.AppID, r.Profile, r.Slot}
		if !timerAppID.MatchString(r.AppID) || len(r.AppID) > 128 || (r.Profile != "" && !ValidParentalProfileID(r.Profile)) || r.Slot < 1 || r.Slot > 2 || r.DueAt.IsZero() || len(r.Version) < 1 || len(r.Version) > 128 || seen[k] {
			return errors.New("invalid community timer")
		}
		seen[k] = true
	}
	return nil
}
func (s *Store) LoadCommunityTimers() ([]CommunityTimer, error) {
	raw, ok, err := s.loadSecretSetting(pluginTimerSettingKey)
	if err != nil || !ok {
		return nil, err
	}
	if len(raw) > 65536 {
		return nil, errors.New("community timer data too large")
	}
	var rows []CommunityTimer
	if err = json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	return rows, validateCommunityTimers(rows)
}
func (s *Store) SaveCommunityTimers(rows []CommunityTimer) error {
	if err := validateCommunityTimers(rows); err != nil {
		return err
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return s.saveSecretSetting(pluginTimerSettingKey, string(raw))
}
