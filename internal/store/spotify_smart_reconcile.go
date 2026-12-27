package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

const smartSyncManifestKey = "spotify.smart-sync.manifest"

type syncManifest struct {
	Scope     string                `json:"scope"`
	Owned     map[string]string     `json:"owned"`
	Ignored   map[string]bool       `json:"ignored,omitempty"`
	Conflicts []SpotifySyncConflict `json:"conflicts,omitempty"`
	// Orphans are managed entries no source delivers any more. They stay
	// until a parent decides.
	Orphans []SpotifySyncOrphan `json:"orphans,omitempty"`
}

type SpotifySyncOrphan struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Row   string `json:"row"`
}

// A conflict report belongs to one complete sync snapshot. The revision
// covers the account/configuration scope and the current manual record.
type SpotifySyncConflict struct {
	ID                 string `json:"id"`
	CurrentTitle       string `json:"current_title"`
	CurrentRow         string `json:"current_row"`
	DesiredTitle       string `json:"desired_title"`
	DesiredRow         string `json:"desired_row"`
	Exists             bool   `json:"exists"`
	Ignored            bool   `json:"ignored"`
	Revision           string `json:"revision"`
	CurrentFingerprint string `json:"current_fingerprint"`
}

func syncConflict(scope string, desired, current SpotifyContentItem, found, ignored bool) SpotifySyncConflict {
	id := "spotify-" + desired.ProviderType + "-" + desired.ProviderID
	v := SpotifySyncConflict{ID: id, CurrentTitle: current.DisplayName, CurrentRow: current.RowID, DesiredTitle: desired.ProviderName, DesiredRow: desired.RowID, Exists: found, Ignored: ignored}
	v.CurrentFingerprint = syncFingerprint(current)
	payload, _ := json.Marshal(v)
	sum := sha256.Sum256(append([]byte(scope+":"+syncFingerprint(current)+":"+syncFingerprint(desired)+":"), payload...))
	v.Revision = hex.EncodeToString(sum[:])
	return v
}

type SpotifySyncCounts struct{ Added, Existing, Updated, Removed, Conflicts, Orphans int }

func syncFingerprint(it SpotifyContentItem) string {
	// Artwork caching is automatic. A user rename, move, reorder, change of
	// playback sort or replacement of the row is a manual edit.
	it.ArtworkCachePath = ""
	raw, _ := json.Marshal(it)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func syncItemTx(tx *sql.Tx, id string) (SpotifyContentItem, bool, error) {
	var it SpotifyContentItem
	e := tx.QueryRow(`SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort FROM spotify_content_items WHERE id=?`, id).Scan(&it.ID, &it.RowID, &it.ProviderType, &it.ProviderID, &it.ProviderURI, &it.ProviderName, &it.DisplayName, &it.SortOrder, &it.CreatedAt, &it.ArtworkURL, &it.ArtworkCachePath, &it.PlaybackSort)
	if errors.Is(e, sql.ErrNoRows) {
		return it, false, nil
	}
	return it, e == nil, e
}
func syncRowTx(tx *sql.Tx, row string) error {
	var provider string
	if e := tx.QueryRow("SELECT provider FROM navigation_nodes WHERE id=? AND node_type='row' AND enabled=1", row).Scan(&provider); e != nil || provider != "spotify" {
		return errors.New("sync destination is not an enabled Spotify row")
	}
	return nil
}

// Reconcile only a complete successful account listing, with an explicit
// opt-in for removal. Never adopt manual records and never prune records
// from another account, configuration or manually edited record.
func (s *Store) ReconcileSpotifySyncItems(scope string, prune bool, items []SpotifyContentItem, destinations ...string) (SpotifySyncCounts, error) {
	return s.ReconcileSpotifySyncItemsKeeping(scope, prune, items, nil, destinations...)
}

// ReconcileSpotifySyncItemsKeeping treats the entries in keep ("type:ID") as
// still delivered. Paused subscriptions are not asked about.
func (s *Store) ReconcileSpotifySyncItemsKeeping(scope string, prune bool, items []SpotifyContentItem, keep map[string]bool, destinations ...string) (SpotifySyncCounts, error) {
	var result SpotifySyncCounts
	if len(scope) != 64 || len(items) > 5000 {
		return result, errors.New("invalid sync snapshot")
	}
	tx, e := s.db.Begin()
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	m := syncManifest{Scope: scope, Owned: map[string]string{}, Ignored: map[string]bool{}}
	var raw string
	e = tx.QueryRow("SELECT value FROM settings WHERE key=?", smartSyncManifestKey).Scan(&raw)
	if e == nil {
		var old syncManifest
		if e = json.Unmarshal([]byte(raw), &old); e != nil {
			return result, e
		}
		if old.Scope == scope {
			m = old
			if m.Owned == nil {
				m.Owned = map[string]string{}
			}
			if m.Ignored == nil {
				m.Ignored = map[string]bool{}
			}
		}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return result, e
	}
	m.Conflicts, m.Orphans = nil, nil
	seen := map[string]bool{}
	validatedRows := map[string]bool{}
	for _, row := range destinations {
		if row == "" {
			continue
		}
		if e = syncRowTx(tx, row); e != nil {
			return result, e
		}
		validatedRows[row] = true
	}
	for _, it := range items {
		if it.ProviderID == "" || !validSpotifyProviderType(it.ProviderType) || strings.TrimSpace(it.ProviderName) == "" {
			return result, errors.New("invalid sync item")
		}
		if !validatedRows[it.RowID] {
			if e = syncRowTx(tx, it.RowID); e != nil {
				return result, e
			}
			validatedRows[it.RowID] = true
		}
		id := "spotify-" + it.ProviderType + "-" + it.ProviderID
		if seen[id] {
			continue
		}
		seen[id] = true
		current, found, e := syncItemTx(tx, id)
		if e != nil {
			return result, e
		}
		old, owned := m.Owned[id]
		if m.Ignored[id] {
			if len(m.Conflicts) < 250 {
				m.Conflicts = append(m.Conflicts, syncConflict(scope, it, current, found, true))
			}
			result.Conflicts++
			continue
		}
		if owned && (!found || syncFingerprint(current) != old) {
			// A parent removed or edited a sync record. Keep their decision.
			delete(m.Owned, id)
			if !found {
				m.Ignored[id] = true
				if len(m.Conflicts) < 250 {
					m.Conflicts = append(m.Conflicts, syncConflict(scope, it, current, false, true))
				}
				result.Conflicts++
				continue
			}
			owned = false
		}
		if found {
			if !owned {
				if len(m.Conflicts) < 250 {
					m.Conflicts = append(m.Conflicts, syncConflict(scope, it, current, true, false))
				}
				result.Existing++
				result.Conflicts++
				continue
			}
			if current.ProviderName == it.ProviderName && current.DisplayName == it.ProviderName && current.RowID == it.RowID && current.ArtworkURL == it.ArtworkURL {
				result.Existing++
				continue
			}
			// Only unchanged managed items are refreshed; preserve playback sort and position.
			_, e = tx.Exec("UPDATE spotify_content_items SET row_id=?,provider_name=?,display_name=?,artwork_url=?,artwork_cache_path=CASE WHEN artwork_url=? THEN artwork_cache_path ELSE '' END WHERE id=?", it.RowID, it.ProviderName, it.ProviderName, it.ArtworkURL, it.ArtworkURL, id)
			if e != nil {
				return result, e
			}
			result.Updated++
		} else {
			_, e = tx.Exec(`INSERT INTO spotify_content_items(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort) VALUES(?,?,?,?,?,?,?,(SELECT COALESCE(MAX(sort_order),0)+1 FROM spotify_content_items WHERE row_id=?),?,?,'','spotify')`, id, it.RowID, it.ProviderType, it.ProviderID, it.ProviderURI, it.ProviderName, it.ProviderName, it.RowID, time.Now().UTC().Format(time.RFC3339Nano), it.ArtworkURL)
			if e != nil {
				return result, e
			}
			result.Added++
		}
		stored, found, e := syncItemTx(tx, id)
		if e != nil || !found {
			return result, errors.New("cannot verify sync write")
		}
		m.Owned[id] = syncFingerprint(stored)
	}
	for id, fingerprint := range m.Owned {
		if seen[id] || keep["*"] || keep[strings.Replace(strings.TrimPrefix(id, "spotify-"), "-", ":", 1)] {
			continue
		}
		it, found, e := syncItemTx(tx, id)
		if e != nil {
			return result, e
		}
		if !found || syncFingerprint(it) != fingerprint {
			if !found {
				m.Ignored[id] = true
			}
			delete(m.Owned, id)
			continue
		}
		if prune {
			if _, e = tx.Exec("DELETE FROM spotify_content_items WHERE id=?", id); e != nil {
				return result, e
			}
			delete(m.Owned, id)
			result.Removed++
			continue
		}
		result.Orphans++
		if len(m.Orphans) < 250 {
			m.Orphans = append(m.Orphans, SpotifySyncOrphan{ID: id, Title: it.DisplayName, Row: it.RowID})
		}
	}
	if len(m.Owned)+len(m.Ignored) > 10000 {
		return result, errors.New("managed sync history limit exceeded")
	}
	data, e := json.Marshal(m)
	if e != nil {
		return result, e
	}
	_, e = tx.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, smartSyncManifestKey, string(data), time.Now().UTC().Format(time.RFC3339Nano))
	if e != nil {
		return result, e
	}
	if e = tx.Commit(); e != nil {
		return result, e
	}
	return result, nil
}

// AdoptSpotifySyncScope moves the history of an earlier scope to the current
// one, so that what was imported stays managed. Any other history is left to
// the reconciliation, which starts afresh and never removes anything then.
func (s *Store) AdoptSpotifySyncScope(from, to string) error {
	return s.editSyncManifest(func(_ *sql.Tx, m *syncManifest) error {
		if m.Scope == from {
			m.Scope = to
		}
		return nil
	})
}

// SpotifySyncOrphans lists the entries waiting for "keep or remove".
func (s *Store) SpotifySyncOrphans() ([]SpotifySyncOrphan, error) {
	raw, ok, e := s.loadSecretSetting(smartSyncManifestKey)
	if e != nil || !ok {
		return nil, e
	}
	var m syncManifest
	if e = json.Unmarshal([]byte(raw), &m); e != nil {
		return nil, e
	}
	sort.Slice(m.Orphans, func(i, j int) bool { return m.Orphans[i].ID < m.Orphans[j].ID })
	return m.Orphans, nil
}

// ResolveSpotifySyncOrphan keeps the entry as a manual one, or removes it if
// nobody has changed it since it was imported.
func (s *Store) ResolveSpotifySyncOrphan(scope, id, action string) error {
	if action != "keep" && action != "remove" {
		return errors.New("invalid decision")
	}
	return s.editSyncManifest(func(tx *sql.Tx, m *syncManifest) error {
		i := slices.IndexFunc(m.Orphans, func(o SpotifySyncOrphan) bool { return o.ID == id })
		if m.Scope != scope || i < 0 {
			return errors.New("entry changed; synchronize again")
		}
		if action == "remove" {
			current, found, e := syncItemTx(tx, id)
			if e != nil {
				return e
			}
			if found && syncFingerprint(current) != m.Owned[id] {
				return errors.New("entry was edited; delete it in the media list")
			}
			if _, e = tx.Exec("DELETE FROM spotify_content_items WHERE id=?", id); e != nil {
				return e
			}
		}
		delete(m.Owned, id)
		m.Orphans = slices.Delete(m.Orphans, i, i+1)
		return nil
	})
}

func (s *Store) editSyncManifest(edit func(*sql.Tx, *syncManifest) error) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var raw string
	e = tx.QueryRow("SELECT value FROM settings WHERE key=?", smartSyncManifestKey).Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	var m syncManifest
	if e = json.Unmarshal([]byte(raw), &m); e != nil {
		return e
	}
	if e = edit(tx, &m); e != nil {
		return e
	}
	data, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE settings SET value=?,updated_at=? WHERE key=?", string(data), time.Now().UTC().Format(time.RFC3339Nano), smartSyncManifestKey); e != nil {
		return e
	}
	return tx.Commit()
}

// Only Admin consumes these conflict reports, never a public/remote status.
func (s *Store) SpotifySyncConflicts() ([]SpotifySyncConflict, error) {
	raw, ok, e := s.loadSecretSetting(smartSyncManifestKey)
	if e != nil || !ok {
		return nil, e
	}
	var m syncManifest
	if e = json.Unmarshal([]byte(raw), &m); e != nil {
		return nil, e
	}
	return m.Conflicts, nil
}

// A decision changes ownership only. Media data changes on the next
// complete reconciliation of the same account/configuration scope.
func (s *Store) ResolveSpotifySyncConflict(scope, id, revision, action string) error {
	if action != "adopt" && action != "ignore" && action != "restore" {
		return errors.New("invalid conflict decision")
	}
	if len(scope) != 64 || len(revision) != 64 || len(id) > 150 {
		return errors.New("invalid conflict reference")
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var raw string
	if e = tx.QueryRow("SELECT value FROM settings WHERE key=?", smartSyncManifestKey).Scan(&raw); e != nil {
		return e
	}
	var m syncManifest
	if e = json.Unmarshal([]byte(raw), &m); e != nil {
		return e
	}
	if m.Scope != scope {
		return errors.New("sync account or configuration changed; synchronize again")
	}
	idx := -1
	for i, v := range m.Conflicts {
		if v.ID == id && v.Revision == revision {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("conflict changed; refresh after synchronization")
	}
	conflict := m.Conflicts[idx]
	current, found, e := syncItemTx(tx, id)
	if e != nil {
		return e
	}
	if found != conflict.Exists || syncFingerprint(current) != conflict.CurrentFingerprint {
		return errors.New("media changed; synchronize again")
	}
	if m.Owned == nil {
		m.Owned = map[string]string{}
	}
	if m.Ignored == nil {
		m.Ignored = map[string]bool{}
	}
	switch action {
	case "adopt":
		if !found {
			return errors.New("missing media; use restore")
		}
		delete(m.Ignored, id)
		m.Owned[id] = syncFingerprint(current)
	case "ignore":
		delete(m.Owned, id)
		m.Ignored[id] = true
	case "restore":
		if found || !m.Ignored[id] {
			return errors.New("restore requires a deleted managed item")
		}
		delete(m.Ignored, id)
		delete(m.Owned, id)
	}
	m.Conflicts = append(m.Conflicts[:idx], m.Conflicts[idx+1:]...)
	if len(m.Owned)+len(m.Ignored) > 10000 {
		return errors.New("managed sync history limit exceeded")
	}
	data, e := json.Marshal(m)
	if e != nil {
		return e
	}
	_, e = tx.Exec("UPDATE settings SET value=?,updated_at=? WHERE key=?", string(data), time.Now().UTC().Format(time.RFC3339Nano), smartSyncManifestKey)
	if e != nil {
		return e
	}
	return tx.Commit()
}
