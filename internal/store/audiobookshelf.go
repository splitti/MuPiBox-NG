package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// AudiobookshelfConfig is the server a box streams audiobooks from. The token
// is stored separately, like the other provider tokens, and never returned.
type AudiobookshelfConfig struct {
	ServerURL        string   `json:"server_url"`
	AllowPrivateHTTP bool     `json:"allow_private_http"`
	Libraries        []string `json:"libraries"`
	// Sync exchanges progress with the account of the token, for exactly one
	// profile: SyncProfile ("" on a box without profiles).
	Sync        bool   `json:"sync"`
	SyncProfile string `json:"sync_profile"`
}

// AudiobookPosition is where one profile stopped in a book. It counts over
// all files of the book.
type AudiobookPosition struct {
	Title    string  `json:"title"`
	Library  string  `json:"library"`
	Current  float64 `json:"current"`
	Duration float64 `json:"duration"`
	Finished bool    `json:"finished,omitempty"`
	At       int64   `json:"at"`                // Unix milliseconds
	Pending  bool    `json:"pending,omitempty"` // not yet on the server
}

const (
	absConfigKey    = "audiobookshelf.config"
	absPositionsKey = "audiobookshelf.positions"
	absTokenKey     = "provider.audiobookshelf.token"
	absMaxPositions = 200
)

func (s *Store) LoadAudiobookshelf() (AudiobookshelfConfig, error) {
	out := AudiobookshelfConfig{Libraries: []string{}}
	raw, ok, err := s.loadSecretSetting(absConfigKey)
	if err != nil || !ok {
		return out, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func (s *Store) SaveAudiobookshelf(v AudiobookshelfConfig) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.saveSecretSetting(absConfigKey, string(raw))
}

func (s *Store) LoadAudiobookshelfToken() (string, error) {
	v, _, err := s.loadSecretSetting(absTokenKey)
	return v, err
}

func (s *Store) SaveAudiobookshelfToken(v string) error {
	return s.saveSecretSetting(absTokenKey, strings.TrimSpace(v))
}

func (s *Store) loadAudiobookPositions() (map[string]map[string]AudiobookPosition, error) {
	out := map[string]map[string]AudiobookPosition{}
	raw, ok, err := s.loadSecretSetting(absPositionsKey)
	if err != nil || !ok {
		return out, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func audiobookPositionsTx(tx *sql.Tx) (map[string]map[string]AudiobookPosition, error) {
	out := map[string]map[string]AudiobookPosition{}
	var raw string
	err := tx.QueryRow("SELECT value FROM settings WHERE key=?", absPositionsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func (s *Store) AudiobookPositions(profile string) (map[string]AudiobookPosition, error) {
	all, err := s.loadAudiobookPositions()
	if all[profile] == nil {
		return map[string]AudiobookPosition{}, err
	}
	return all[profile], err
}

// SaveAudiobookPosition keeps the newest books of a profile and never puts an
// older position over a newer one.
func (s *Store) SaveAudiobookPosition(profile, book string, v AudiobookPosition) error {
	// One transaction: importing or deleting a profile writes the same value.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	all, err := audiobookPositionsTx(tx)
	if err != nil {
		return err
	}
	if all[profile] == nil {
		all[profile] = map[string]AudiobookPosition{}
	}
	if v.At == 0 {
		v.At = time.Now().UnixMilli()
	}
	if all[profile][book].At > v.At {
		return nil
	}
	all[profile][book] = v
	if books := all[profile]; len(books) > absMaxPositions {
		ids := make([]string, 0, len(books))
		for id := range books {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return books[ids[i]].At > books[ids[j]].At })
		for _, id := range ids[absMaxPositions:] {
			delete(books, id)
		}
	}
	if err := saveAudiobookPositionsTx(tx, all); err != nil {
		return err
	}
	return tx.Commit()
}

func saveAudiobookPositionsTx(tx *sql.Tx, all map[string]map[string]AudiobookPosition) error {
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at",
		absPositionsKey, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// deleteAudiobookProfile removes what belongs to a deleted profile.
func deleteAudiobookProfile(tx *sql.Tx, id string) error {
	for _, key := range []string{absPositionsKey, absConfigKey} {
		var raw string
		err := tx.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var next []byte
		if key == absPositionsKey {
			all := map[string]map[string]AudiobookPosition{}
			if err := json.Unmarshal([]byte(raw), &all); err != nil {
				return err
			}
			delete(all, id)
			next, err = json.Marshal(all)
		} else {
			var cfg AudiobookshelfConfig
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				return err
			}
			if cfg.SyncProfile != id {
				continue
			}
			cfg.Sync, cfg.SyncProfile = false, ""
			next, err = json.Marshal(cfg)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE settings SET value=? WHERE key=?", string(next), key); err != nil {
			return err
		}
	}
	return nil
}
