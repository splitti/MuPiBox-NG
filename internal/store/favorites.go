package store

import (
	"errors"
	"strings"
	"time"
)

// MediaFavorite stores the provider-neutral navigation/playback descriptor.
// Secrets and ephemeral playback stream URLs are never saved here.
type MediaFavorite struct {
	Key      string `json:"key"`
	ItemJSON string `json:"-"`
	AddedAt  string `json:"added_at"`
}

func (s *Store) ListMediaFavorites() ([]MediaFavorite, error) {
	rows, err := s.db.Query(`SELECT media_key,item_json,added_at FROM media_favorites ORDER BY added_at DESC,media_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaFavorite{}
	for rows.Next() {
		var item MediaFavorite
		if err = rows.Scan(&item.Key, &item.ItemJSON, &item.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ToggleMediaFavorite(key, body string) (bool, error) {
	if len(key) == 0 || len(key) > 1024 || strings.TrimSpace(key) != key || len(body) == 0 || len(body) > 16384 {
		return false, errors.New("invalid favorite media descriptor")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRow(`SELECT COUNT(*) FROM media_favorites WHERE media_key=?`, key).Scan(&exists)
	if err != nil {
		return false, err
	}
	if exists > 0 {
		if _, err = tx.Exec(`DELETE FROM media_favorites WHERE media_key=?`, key); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	var n int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM media_favorites`).Scan(&n); err != nil {
		return false, err
	}
	if n >= 500 {
		return false, errors.New("maximum of 500 favorites reached")
	}
	_, err = tx.Exec(`INSERT INTO media_favorites(media_key,item_json,added_at) VALUES(?,?,?)`, key, body, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) DeleteMediaFavorite(key string) error {
	_, err := s.db.Exec(`DELETE FROM media_favorites WHERE media_key=?`, key)
	return err
}
