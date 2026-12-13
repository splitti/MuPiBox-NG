package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Admin shortcuts are stored separately from BoxSettings. An unrelated
// settings autosave must never accidentally replace the dashboard selection.
var adminFavoriteRoute = regexp.MustCompile(`^[a-z0-9-]{2,32}(?:/[a-z0-9-]{2,40})?$`)

const adminFavoriteLimit = 24

func ValidateAdminFavorites(routes []string) error {
	if len(routes) > adminFavoriteLimit {
		return fmt.Errorf("maximum %d pinned pages", adminFavoriteLimit)
	}
	seen := make(map[string]bool)
	for _, route := range routes {
		if !adminFavoriteRoute.MatchString(route) || seen[route] {
			return errors.New("invalid or duplicate admin dashboard route")
		}
		if route == "quick" || route == "settings" || strings.HasPrefix(route, "settings/") {
			return errors.New("pin a settings page instead of its category")
		}
		seen[route] = true
	}
	return nil
}
func (s *Store) LoadAdminFavorites() ([]string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin.dashboard.favorites'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var routes []string
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		return nil, err
	}
	if err := ValidateAdminFavorites(routes); err != nil {
		return nil, err
	}
	return routes, nil
}
func (s *Store) SaveAdminFavorites(routes []string) error {
	if err := ValidateAdminFavorites(routes); err != nil {
		return err
	}
	raw, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('admin.dashboard.favorites',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
