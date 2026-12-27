package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

const (
	smartSyncSubscriptionsKey = "spotify.smart-sync.subscriptions"
	// The settings as they were before 1.2.0 first changed them; the history of
	// imported entries of 1.1.3 is bound to them.
	smartSyncLegacyKey = "spotify.smart-sync.before-1.2.0"
)

// KeepLegacySpotifySmartSync records the settings once, before the first change.
func (s *Store) KeepLegacySpotifySmartSync() error {
	if _, ok, e := s.loadSecretSetting(smartSyncLegacyKey); e != nil || ok {
		return e
	}
	cfg, e := s.LoadSpotifySmartSync()
	if e != nil {
		return e
	}
	return s.saveStructSetting(smartSyncLegacyKey, cfg)
}

func (s *Store) LegacySpotifySmartSync() (SpotifySmartSyncConfig, bool, error) {
	var cfg SpotifySmartSyncConfig
	raw, ok, e := s.loadSecretSetting(smartSyncLegacyKey)
	if e != nil || !ok {
		return cfg, false, e
	}
	e = json.Unmarshal([]byte(raw), &cfg)
	return cfg, e == nil, e
}

// RemoveHiddenSpotifySyncItem removes an imported entry a parent has hidden,
// unless somebody changed it since the import.
func (s *Store) RemoveHiddenSpotifySyncItem(item string) error {
	id := "spotify-" + strings.Replace(item, ":", "-", 1)
	return s.editSyncManifest(func(tx *sql.Tx, m *syncManifest) error {
		current, found, e := syncItemTx(tx, id)
		if e != nil || !found || m.Owned[id] != syncFingerprint(current) {
			return e
		}
		if _, e = tx.Exec("DELETE FROM spotify_content_items WHERE id=?", id); e != nil {
			return e
		}
		delete(m.Owned, id)
		return nil
	})
}

// SpotifySubscription holds what is known about one Smart Sync source besides
// the configuration itself. The key is "album:ID", "artist:ID", "playlist:ID"
// or "prefix". Releases up to 1.1.3 never read it.
type SpotifySubscription struct {
	Name   string   `json:"name,omitempty"`
	Cover  string   `json:"cover,omitempty"`
	Paused bool     `json:"paused,omitempty"`
	RowID  string   `json:"row_id,omitempty"`
	Hidden []string `json:"hidden,omitempty"`
	// Titles keeps the names of hidden entries, which leave the media list.
	Titles  map[string]string `json:"titles,omitempty"`
	Updated string            `json:"updated,omitempty"`
	// Items are the "type:ID" keys of the last successful run, New those
	// that appeared after the first one and were not looked at yet.
	Items []string          `json:"items,omitempty"`
	New   map[string]string `json:"new,omitempty"`
}

func (s *Store) SpotifySubscriptions() (map[string]SpotifySubscription, error) {
	out := map[string]SpotifySubscription{}
	raw, ok, e := s.loadSecretSetting(smartSyncSubscriptionsKey)
	if e != nil || !ok {
		return out, e
	}
	e = json.Unmarshal([]byte(raw), &out)
	return out, e
}

func (s *Store) SaveSpotifySubscriptions(v map[string]SpotifySubscription) error {
	return s.saveStructSetting(smartSyncSubscriptionsKey, v)
}

// SpotifyRowEnabled tells whether imports may go to this row.
func (s *Store) SpotifyRowEnabled(row string) bool {
	tx, e := s.db.Begin()
	if e != nil {
		return false
	}
	defer tx.Rollback()
	return syncRowTx(tx, row) == nil
}
