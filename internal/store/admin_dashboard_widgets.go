package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type AdminDashboardWidgets struct {
	Controls []string `json:"controls"`
	Health   []string `json:"health"`
}

func DefaultAdminDashboardWidgets() AdminDashboardWidgets {
	return AdminDashboardWidgets{Controls: []string{"playback", "volume", "tts"}, Health: []string{"system", "battery", "fan", "power"}}
}

func ValidateAdminDashboardWidgets(layout AdminDashboardWidgets) error {
	for _, section := range []struct {
		keys    []string
		allowed map[string]bool
	}{
		{layout.Controls, map[string]bool{"playback": true, "volume": true, "tts": true}},
		{layout.Health, map[string]bool{"system": true, "battery": true, "fan": true, "power": true}},
	} {
		seen := map[string]bool{}
		for _, key := range section.keys {
			if !section.allowed[key] || seen[key] {
				return fmt.Errorf("invalid or duplicate dashboard widget: %q", key)
			}
			seen[key] = true
		}
	}
	if layout.Controls == nil || layout.Health == nil {
		return errors.New("dashboard layout must contain both sections")
	}
	return nil
}

func (s *Store) LoadAdminDashboardWidgets() (AdminDashboardWidgets, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin.dashboard.widgets'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultAdminDashboardWidgets(), nil
	}
	if err != nil {
		return AdminDashboardWidgets{}, err
	}
	var layout AdminDashboardWidgets
	if err = json.Unmarshal([]byte(raw), &layout); err != nil {
		return layout, err
	}
	return layout, ValidateAdminDashboardWidgets(layout)
}

func (s *Store) SaveAdminDashboardWidgets(layout AdminDashboardWidgets) error {
	if err := ValidateAdminDashboardWidgets(layout); err != nil {
		return err
	}
	raw, err := json.Marshal(layout)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('admin.dashboard.widgets',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
