package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
)

func (v ProviderSettings) SpotifyAllowed() bool {
	return v.Spotify.Enabled && v.Spotify.TermsAccepted
}

// SpotifyAllowed reads the scalar flags without cloning cached box settings.
func (s *Store) SpotifyAllowed() bool {
	s.boxSettingsMu.RLock()
	allowed, cached := s.boxSettings.Providers.SpotifyAllowed(), s.boxSettingsOK
	s.boxSettingsMu.RUnlock()
	if cached {
		return allowed
	}
	settings, ok, err := s.LoadBoxSettings()
	return err == nil && ok && settings.Providers.SpotifyAllowed()
}

// SpotifyAllowedOnDisk is used by systemd before starting either Connect
// backend. It opens the existing database read-only without running migrations.
func SpotifyAllowedOnDisk(ctx context.Context, path string) (bool, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	path = filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" && path[0] != '/' {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_busy_timeout=1000"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return false, err
	}
	defer db.Close()
	settings, err := readSpotifySettings(ctx, db)
	return err == nil && settings.SpotifyAllowed(), err
}

type spotifyPolicyReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readSpotifySettings(ctx context.Context, db spotifyPolicyReader) (ProviderSettings, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='box.settings'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ProviderSettings{}, nil
	}
	if err != nil {
		return ProviderSettings{}, err
	}
	var settings struct {
		Providers ProviderSettings `json:"providers"`
	}
	err = json.Unmarshal([]byte(raw), &settings)
	return settings.Providers, err
}
