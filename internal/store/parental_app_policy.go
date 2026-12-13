package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Parent app policy edits deliberately exclude the master parental switch,
// provider restrictions, device credentials and the rest of Admin settings.
type ParentAppPolicyChange struct {
	Revision  string `json:"revision"`
	Action    string `json:"action"`
	Enabled   *bool  `json:"enabled,omitempty"`
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	Weekday   string `json:"weekday,omitempty"`
	Confirmed bool   `json:"confirmed"`
}

var ErrParentAppPolicyChanged = errors.New("parent policy changed; refresh first")

// Include the global quiet windows so a stale per-day edit cannot erase a
// new window created in Admin. Do not include any credentials.
func ParentAppPolicyRevision(s ParentalControlSettings) string {
	data, _ := json.Marshal(struct {
		Enabled, Schedule, Listening, Game bool
		Start, End                         string
		Quiet                              []ParentalQuietWindow
	}{s.Enabled, s.ScheduleEnabled, s.DailyLimitsEnabled, s.GameLimitsEnabled, s.AllowedStart, s.AllowedEnd, s.QuietWindows})
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func (s *Store) ChangeParentAppPolicy(in ParentAppPolicyChange) error {
	if !in.Confirmed || len(in.Revision) != 64 {
		return errors.New("confirmation and current policy revision required")
	}
	s.invalidateBoxSettingsCache()
	defer s.invalidateBoxSettingsCache()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var raw string
	if e = tx.QueryRow("SELECT value FROM settings WHERE key='box.settings'").Scan(&raw); e != nil {
		return e
	}
	var cfg BoxSettings
	if e = json.Unmarshal([]byte(raw), &cfg); e != nil {
		return e
	}
	normalizeBoxSettings(&cfg)
	p := cfg.ParentalControl
	if ParentAppPolicyRevision(p) != in.Revision {
		return ErrParentAppPolicyChanged
	}
	patch := map[string]any{}
	switch in.Action {
	case "listening_enabled", "game_enabled":
		if in.Enabled == nil || in.Start != "" || in.End != "" || in.Weekday != "" {
			return errors.New("invalid limit mode")
		}
		field := "daily_limits_enabled"
		if in.Action == "game_enabled" {
			field = "game_limits_enabled"
		}
		patch[field] = *in.Enabled
	case "schedule":
		if in.Enabled == nil || in.Weekday != "" || !parentalTimeRE.MatchString(in.Start) || !parentalTimeRE.MatchString(in.End) || (*in.Enabled && in.Start == in.End) {
			return errors.New("invalid allowed hours")
		}
		patch["schedule_enabled"] = *in.Enabled
		patch["allowed_start"] = in.Start
		patch["allowed_end"] = in.End
	case "quiet_day":
		if in.Enabled != nil || !ValidParentalWeekdays[in.Weekday] || (in.Start != "" || in.End != "") && (!parentalTimeRE.MatchString(in.Start) || !parentalTimeRE.MatchString(in.End) || in.Start == in.End) {
			return errors.New("invalid quiet hours")
		}
		// Keep unknown fields on the other windows, including windows shared
		// with other weekdays. Only their weekday membership may change.
		var doc struct {
			Parental struct {
				Quiet []map[string]json.RawMessage `json:"quiet_windows"`
			} `json:"parental_control"`
		}
		if e = json.Unmarshal([]byte(raw), &doc); e != nil {
			return e
		}
		if len(doc.Parental.Quiet) != len(p.QuietWindows) || len(p.QuietWindows) > 64 {
			return errors.New("edit complex quiet schedule in local Admin")
		}
		windows := []map[string]json.RawMessage{}
		for i, w := range p.QuietWindows {
			days := []string{}
			removed := false
			for _, day := range w.Weekdays {
				if day != in.Weekday {
					days = append(days, day)
				} else {
					removed = true
				}
			}
			if !removed {
				windows = append(windows, doc.Parental.Quiet[i])
				continue
			}
			if len(days) == 0 {
				continue
			}
			data, e := json.Marshal(days)
			if e != nil {
				return e
			}
			entry := doc.Parental.Quiet[i]
			if entry == nil {
				return errors.New("invalid stored quiet window")
			}
			entry["weekdays"] = data
			windows = append(windows, entry)
		}
		if in.Start != "" {
			b, e := json.Marshal(ParentalQuietWindow{Name: "Quiet " + in.Weekday, Enabled: true, Weekdays: []string{in.Weekday}, Start: in.Start, End: in.End})
			if e != nil {
				return e
			}
			var entry map[string]json.RawMessage
			if e = json.Unmarshal(b, &entry); e != nil {
				return e
			}
			windows = append(windows, entry)
		}
		if len(windows) > 64 {
			return fmt.Errorf("too many quiet windows")
		}
		patch["quiet_windows"] = windows
	default:
		return errors.New("unsupported parent policy action")
	}
	data, e := json.Marshal(map[string]any{"parental_control": patch})
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE settings SET value=json_patch(value,?),updated_at=? WHERE key='box.settings'", string(data), time.Now().UTC().Format(time.RFC3339Nano)); e != nil {
		return e
	}
	return tx.Commit()
}
