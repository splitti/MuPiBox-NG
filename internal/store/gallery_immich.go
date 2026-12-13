package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Gallery Immich credentials are deliberately stored apart from the public
// BoxSettings JSON. The key must never be serialized to the Touch UI.
func (s *Store) SaveGalleryImmichKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		_, err := s.db.Exec("DELETE FROM settings WHERE key=?", "gallery.immich.api_key")
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		"gallery.immich.api_key", key, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) LoadGalleryImmichKey() (string, bool, error) {
	var key string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", "gallery.immich.api_key").Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return key, key != "", err
}
