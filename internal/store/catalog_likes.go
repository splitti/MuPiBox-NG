package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Catalog likes belong to the MuPiBox, not to a particular installed app
// version. Keeping them in the normal SQLite state ensures they are included
// in database snapshots and survive release updates, restores and rollbacks.
const catalogLikesSettingKey = "community_app_catalog_likes"

var catalogLikesWriteMu sync.Mutex

func (s *Store) loadCatalogLikes() (map[string]bool, bool, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", catalogLikesSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]bool{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) > 64*1024 {
		return nil, true, errors.New("catalog likes setting too large")
	}
	likes := make(map[string]bool)
	if err := json.Unmarshal([]byte(raw), &likes); err != nil {
		return nil, true, fmt.Errorf("invalid catalog likes setting: %w", err)
	}
	if likes == nil {
		likes = make(map[string]bool)
	}
	for id, liked := range likes {
		if !liked {
			delete(likes, id)
		}
	}
	return likes, true, nil
}

// LoadCatalogLikes returns whether the SQLite row exists. A missing row is
// distinct from an empty set so the API can import the legacy JSON file once.
func (s *Store) LoadCatalogLikes() (map[string]bool, bool, error) {
	return s.loadCatalogLikes()
}

func (s *Store) saveCatalogLikes(likes map[string]bool) error {
	raw, err := json.Marshal(likes)
	if err != nil {
		return err
	}
	if len(raw) > 64*1024 {
		return errors.New("too many catalog likes")
	}
	_, err = s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		catalogLikesSettingKey, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// InitializeCatalogLikes performs a first-run migration without clobbering a
// vote written concurrently by another request.
func (s *Store) InitializeCatalogLikes(legacy map[string]bool) (map[string]bool, error) {
	catalogLikesWriteMu.Lock()
	defer catalogLikesWriteMu.Unlock()
	current, exists, err := s.loadCatalogLikes()
	if err != nil {
		return nil, err
	}
	if exists {
		return current, nil
	}
	if legacy == nil {
		legacy = make(map[string]bool)
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		return nil, err
	}
	if len(raw) > 64*1024 {
		return nil, errors.New("too many legacy catalog likes")
	}
	_, err = s.db.Exec(`INSERT OR IGNORE INTO settings(key,value,updated_at) VALUES(?,?,?)`,
		catalogLikesSettingKey, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	current, _, err = s.loadCatalogLikes()
	return current, err
}

// SetCatalogLike serializes read-modify-write operations and persists the
// resulting votes in the database used by the normal MuPiBox backups.
func (s *Store) SetCatalogLike(id string, liked bool) (map[string]bool, error) {
	catalogLikesWriteMu.Lock()
	defer catalogLikesWriteMu.Unlock()
	likes, _, err := s.loadCatalogLikes()
	if err != nil {
		return nil, err
	}
	if liked {
		likes[id] = true
	} else {
		delete(likes, id)
	}
	if err := s.saveCatalogLikes(likes); err != nil {
		return nil, err
	}
	return likes, nil
}
