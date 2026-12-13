package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// Only stable identities are persisted, never stream URLs or credentials.
type StartupPlayback struct {
	Provider   string `json:"provider,omitempty"`
	FolderID   string `json:"folder_id,omitempty"`
	TrackID    string `json:"track_id,omitempty"`
	PositionMS int64  `json:"position_ms,omitempty"`
}

const startupPlaybackKey = "player.startup_playback"

func (s *Store) LoadStartupPlayback() (StartupPlayback, error) {
	var raw string
	var value StartupPlayback
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", startupPlaybackKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	err = json.Unmarshal([]byte(raw), &value)
	return value, err
}

func (s *Store) SaveStartupPlayback(value StartupPlayback) error {
	return s.saveStructSetting(startupPlaybackKey, value)
}
