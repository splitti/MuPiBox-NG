package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Profile media bookmarks are deliberately separate from portable, box-wide
// favorites and from the frequently updated parental runtime document.
type profileFavoriteEntry struct {
	Key      string `json:"key"`
	ItemJSON string `json:"item_json"`
	AddedAt  string `json:"added_at"`
}

func profileFavoritesKey(id string) string { return "parental.favorites." + id }
func decodeProfileFavorites(raw string) ([]profileFavoriteEntry, error) {
	out := []profileFavoriteEntry{}
	if len(raw) > 12*1024*1024 {
		return nil, errors.New("profile favorites exceed size limit")
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if len(out) > 500 {
		return nil, errors.New("profile favorites exceed count limit")
	}
	return out, nil
}
func (s *Store) ListProfileFavorites(id string) ([]MediaFavorite, error) {
	if id == "" {
		return s.ListMediaFavorites()
	}
	if !ValidParentalProfileID(id) {
		return nil, errors.New("invalid profile")
	}
	raw, ok, err := s.loadSecretSetting(profileFavoritesKey(id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return []MediaFavorite{}, nil
	}
	items, err := decodeProfileFavorites(raw)
	if err != nil {
		return nil, err
	}
	out := make([]MediaFavorite, 0, len(items))
	for _, v := range items {
		out = append(out, MediaFavorite{Key: v.Key, ItemJSON: v.ItemJSON, AddedAt: v.AddedAt})
	}
	return out, nil
}
func (s *Store) ToggleProfileFavorite(id, key, body string) (bool, error) {
	if id == "" {
		return s.ToggleMediaFavorite(key, body)
	}
	if !ValidParentalProfileID(id) || len(key) == 0 || len(key) > 1024 || strings.TrimSpace(key) != key || len(body) == 0 || len(body) > 16384 {
		return false, errors.New("invalid profile favorite")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw string
	items := []profileFavoriteEntry{}
	err = tx.QueryRow("SELECT value FROM settings WHERE key=?", profileFavoritesKey(id)).Scan(&raw)
	if err == nil {
		items, err = decodeProfileFavorites(raw)
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return false, err
	}
	saved := true
	for i, v := range items {
		if v.Key == key {
			items = append(items[:i], items[i+1:]...)
			saved = false
			break
		}
	}
	if saved {
		if len(items) >= 500 {
			return false, errors.New("maximum of 500 profile favorites reached")
		}
		items = append([]profileFavoriteEntry{{Key: key, ItemJSON: body, AddedAt: time.Now().UTC().Format(time.RFC3339Nano)}}, items...)
	}
	data, err := json.Marshal(items)
	if err != nil || len(data) > 12*1024*1024 {
		return false, errors.New("profile favorites exceed size limit")
	}
	_, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at", profileFavoritesKey(id), string(data), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	return saved, tx.Commit()
}
func (s *Store) SaveParentalRuntimeDeletingProfile(r ParentalRuntimeState, id string) error {
	if !ValidParentalProfileID(id) {
		return errors.New("invalid profile")
	}
	return s.saveStructSettingWith(parentalRuntimeSettingKey, NormalizeParentalRuntime(r), func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM settings WHERE key=?", profileFavoritesKey(id)); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM settings WHERE key=?", mediaSearchCatalogPrefix+id); err != nil {
			return err
		}
		if err := deleteAudiobookProfile(tx, id); err != nil {
			return err
		}
		prefix := profileProgressPrefix + id + ":"
		for _, table := range []string{"playback_progress", "listening_history"} {
			if _, err := tx.Exec("DELETE FROM "+table+" WHERE substr(account_id,1,?)=?", len(prefix), prefix); err != nil {
				return err
			}
		}
		for _, table := range []string{"listening_overrides", "listening_album_completions"} {
			if _, err := tx.Exec("DELETE FROM "+table+" WHERE substr(media_key,1,?)=?", len(prefix), prefix); err != nil {
				return err
			}
		}
		return nil
	})
}
