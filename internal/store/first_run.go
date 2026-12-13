package store

import (
	"errors"
	"time"
)

// ClaimInitialAdminPassword atomically claims the first password and creates
// the onboarding marker. A concurrent setup request may not replace it.
func (s *Store) ClaimInitialAdminPassword(hash string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES('admin.password_hash',?,?) ON CONFLICT(key) DO NOTHING", hash, now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	if _, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES('admin.first_run','pending',?) ON CONFLICT(key) DO NOTHING", now); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) FirstRunState() (string, error) {
	state, _, err := s.loadSecretSetting("admin.first_run")
	return state, err
}

func (s *Store) FinishFirstRun(state string) error {
	if state != "completed" && state != "dismissed" {
		return errors.New("invalid setup state")
	}
	return s.saveSecretSetting("admin.first_run", state)
}
