package store

import (
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// Nil means no box preference has been saved yet (legacy browser migration).
func (s *Store) LoadAdminExpertMode() (*bool, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key='admin.expert_mode'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, err
	}
	return &enabled, nil
}

// initializeOnly prevents a stale browser from overwriting an existing choice.
func (s *Store) SaveAdminExpertMode(enabled, initializeOnly bool) error {
	query := "INSERT INTO settings(key,value,updated_at) VALUES('admin.expert_mode',?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at"
	if initializeOnly {
		query = "INSERT INTO settings(key,value,updated_at) VALUES('admin.expert_mode',?,?) ON CONFLICT(key) DO NOTHING"
	}
	_, err := s.db.Exec(query, strconv.FormatBool(enabled), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
