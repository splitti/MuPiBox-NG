package store

import (
	"database/sql"
	"errors"
	"time"
)

// SaveAdminSession persists only a one-way, password-keyed digest of the
// opaque admin session cookie. Never store the plaintext cookie.
func (s *Store) SaveAdminSession(digest string, expires time.Time) error {
	if digest == "" || expires.IsZero() {
		return errors.New("invalid admin session")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM admin_sessions WHERE expires_at<=?`, time.Now().Unix()); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO admin_sessions(token_digest,expires_at) VALUES(?,?)`, digest, expires.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasAdminSession(digest string, now time.Time) (bool, error) {
	if digest == "" {
		return false, nil
	}
	var valid int
	err := s.db.QueryRow(`SELECT 1 FROM admin_sessions WHERE token_digest=? AND expires_at>?`, digest, now.Unix()).Scan(&valid)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return valid == 1, nil
}

func (s *Store) ClearAdminSessions() error {
	_, err := s.db.Exec(`DELETE FROM admin_sessions`)
	return err
}
