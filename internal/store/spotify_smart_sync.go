package store

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

const smartSyncConfigKey = "spotify.smart-sync.config"
const smartSyncStateKey = "spotify.smart-sync.state"

type SpotifySmartSyncConfig struct {
	PinnedAlbums        string `json:"pinned_albums,omitempty"`
	ArtistSubscriptions string `json:"artist_subscriptions,omitempty"`
	PruneManaged        bool   `json:"prune_managed"`
	AudiobookRowID      string `json:"audiobook_row_id,omitempty"`
	ExplicitIDs         string `json:"explicit_ids,omitempty"`
	Enabled             bool   `json:"enabled"`
	Prefix              string `json:"prefix"`
	RowID               string `json:"row_id"`
	IntervalMinutes     int    `json:"interval_minutes"`
	ImportAlbums        bool   `json:"import_albums"`
}

func (c SpotifySmartSyncConfig) Validate() error {
	if len(c.Prefix) < 2 || len(c.Prefix) > 100 || c.Prefix != strings.TrimSpace(c.Prefix) || !validID.MatchString(c.RowID) || c.IntervalMinutes < 15 || c.IntervalMinutes > 1440 {
		return errors.New("invalid Spotify sync settings")
	}
	if c.AudiobookRowID != "" && !validID.MatchString(c.AudiobookRowID) {
		return errors.New("invalid audiobook destination")
	}
	ids := strings.Fields(c.ExplicitIDs)
	if len(ids) > 100 {
		return errors.New("too many explicit playlists")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if len(id) < 1 || len(id) > 64 || seen[id] || strings.IndexFunc(id, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') }) >= 0 {
			return errors.New("invalid explicit playlist ID")
		}
		seen[id] = true
	}
	if _, err := ParseSmartSyncAlbumIDs(c.PinnedAlbums); err != nil {
		return err
	}
	if _, err := ParseSmartSyncArtists(c.ArtistSubscriptions); err != nil {
		return err
	}
	return nil
}

// Artist subscription lines use "ID [album|single|compilation|all] [from-to|all] [excluded IDs,comma-separated|-]".
type SpotifySyncArtist struct {
	ID       string
	Groups   string
	From, To int
	Excluded map[string]bool
}

func validSmartSyncID(id string) bool {
	return len(id) > 0 && len(id) <= 64 && strings.IndexFunc(id, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') }) < 0
}
func ParseSmartSyncAlbumIDs(raw string) ([]string, error) {
	if len(raw) > 6500 {
		return nil, errors.New("too many pinned albums")
	}
	ids := strings.Fields(raw)
	if len(ids) > 100 {
		return nil, errors.New("too many pinned albums")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validSmartSyncID(id) || seen[id] {
			return nil, errors.New("invalid or duplicate pinned album ID")
		}
		seen[id] = true
	}
	return ids, nil
}
func ParseSmartSyncArtists(raw string) ([]SpotifySyncArtist, error) {
	if len(raw) > 12000 {
		return nil, errors.New("artist subscriptions too large")
	}
	out := []SpotifySyncArtist{}
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) > 4 || !validSmartSyncID(f[0]) || seen[f[0]] || len(out) >= 30 {
			return nil, errors.New("invalid or duplicate artist subscription")
		}
		seen[f[0]] = true
		a := SpotifySyncArtist{ID: f[0], Groups: "album", Excluded: map[string]bool{}}
		if len(f) > 1 {
			switch f[1] {
			case "album", "single", "compilation":
				a.Groups = f[1]
			case "all":
				a.Groups = "album,single,compilation"
			default:
				return nil, errors.New("invalid artist album type")
			}
		}
		if len(f) > 2 && f[2] != "all" {
			first, last, ok := strings.Cut(f[2], "-")
			if !ok {
				return nil, errors.New("invalid artist album range")
			}
			x, e := strconv.Atoi(first)
			y, e2 := strconv.Atoi(last)
			if e != nil || e2 != nil || x < 1 || y < x || y > 5000 {
				return nil, errors.New("invalid artist album range")
			}
			a.From, a.To = x, y
		}
		if len(f) > 3 && f[3] != "-" {
			for _, id := range strings.Split(f[3], ",") {
				if !validSmartSyncID(id) || a.Excluded[id] || len(a.Excluded) >= 100 {
					return nil, errors.New("invalid artist exclusions")
				}
				a.Excluded[id] = true
			}
		}
		out = append(out, a)
	}
	return out, nil
}

type SpotifySyncPlaylist struct {
	Name  string `json:"name"`
	Items int    `json:"items"`
}
type SpotifySmartSyncState struct {
	LastRun       string                `json:"last_run"`
	Status        string                `json:"status"`
	Removed       int                   `json:"removed"`
	Updated       int                   `json:"updated"`
	Conflicts     int                   `json:"conflicts"`
	Added         int                   `json:"added"`
	Existing      int                   `json:"existing"`
	Playlists     []SpotifySyncPlaylist `json:"playlists"`
	Subscriptions int                   `json:"subscriptions"`
	RetryAt       string                `json:"retry_at,omitempty"`
	// Missing names sources that are gone, as "album:ID", "artist:ID" or
	// "playlist:ID". While any is missing nothing is removed.
	Missing []string `json:"missing,omitempty"`
	// Orphans counts entries waiting for "keep or remove".
	Orphans int `json:"orphans,omitempty"`
}

func (s *Store) LoadSpotifySmartSync() (SpotifySmartSyncConfig, error) {
	c := SpotifySmartSyncConfig{Prefix: "MuPiBox", IntervalMinutes: 60, ImportAlbums: true}
	raw, ok, e := s.loadSecretSetting(smartSyncConfigKey)
	if e != nil || !ok {
		return c, e
	}
	e = json.Unmarshal([]byte(raw), &c)
	return c, e
}
func (s *Store) SaveSpotifySmartSync(c SpotifySmartSyncConfig) error {
	if e := c.Validate(); e != nil {
		return e
	}
	return s.saveStructSetting(smartSyncConfigKey, c)
}
func (s *Store) LoadSpotifySmartSyncState() (SpotifySmartSyncState, error) {
	var v SpotifySmartSyncState
	raw, ok, e := s.loadSecretSetting(smartSyncStateKey)
	if e != nil || !ok {
		return v, e
	}
	e = json.Unmarshal([]byte(raw), &v)
	return v, e
}
func (s *Store) SaveSpotifySmartSyncState(v SpotifySmartSyncState) error {
	return s.saveStructSetting(smartSyncStateKey, v)
}

// Apply a complete discovery atomically. Existing manual items are never
// moved, renamed, or deleted. No destructive reconciliation on API errors.
func (s *Store) ImportSpotifySyncItems(row string, items []SpotifyContentItem) (added, existing int, err error) {
	if len(items) > 5000 {
		return 0, 0, errors.New("sync item limit exceeded")
	}
	tx, e := s.db.Begin()
	if e != nil {
		return 0, 0, e
	}
	defer tx.Rollback()
	var provider string
	if e = tx.QueryRow("SELECT provider FROM navigation_nodes WHERE id=? AND node_type='row' AND enabled=1", row).Scan(&provider); e != nil || provider != "spotify" {
		return 0, 0, errors.New("sync destination is not an enabled Spotify row")
	}
	for _, it := range items {
		if it.ProviderID == "" || !validSpotifyProviderType(it.ProviderType) || strings.TrimSpace(it.ProviderName) == "" {
			return 0, 0, errors.New("invalid sync item")
		}
		id := "spotify-" + it.ProviderType + "-" + it.ProviderID
		result, e := tx.Exec(`INSERT INTO spotify_content_items(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort)
  VALUES(?,?,?,?,?,?,?,(SELECT COALESCE(MAX(sort_order),0)+1 FROM spotify_content_items WHERE row_id=?),?,?,?,'spotify') ON CONFLICT(id) DO NOTHING`, id, row, it.ProviderType, it.ProviderID, it.ProviderURI, it.ProviderName, it.ProviderName, row, time.Now().UTC().Format(time.RFC3339Nano), it.ArtworkURL, "")
		if e != nil {
			return 0, 0, e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return 0, 0, e
		}
		if n == 0 {
			existing++
		} else {
			added++
		}
	}
	if e = tx.Commit(); e != nil {
		return 0, 0, e
	}
	return added, existing, nil
}
