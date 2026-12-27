package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ListeningRecord is independent of resume checkpoints. 'Completed' never
// falls back to false when a finished audiobook is played again.
type ListeningRecord struct {
	Provider   string `json:"provider"`
	AccountID  string `json:"account_id,omitempty"`
	MediaID    string `json:"media_id"`
	ContextID  string `json:"context_id,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Completed  bool   `json:"completed"`
	PlayCount  int    `json:"play_count"`
}

func (s *Store) recordListening(v Progress, now time.Time) error {
	if v.Provider == "radio" || v.MediaID == "" || (v.PositionMS == 0 && !v.Completed) {
		return nil
	}
	var pastPosition, pastDuration int64
	var pastCompleted, pastCount, cycle int
	var pastContext string
	err := s.db.QueryRow(`SELECT position_ms,duration_ms,completed,play_count,cycle_completed,context_id
        FROM listening_history WHERE provider=? AND account_id=? AND media_id=?`,
		v.Provider, v.AccountID, v.MediaID).Scan(&pastPosition, &pastDuration, &pastCompleted, &pastCount, &cycle, &pastContext)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	duration := v.DurationMS
	if duration <= 0 {
		duration = pastDuration
	}
	// Only mark near EOF when there is evidence that the recording was
	// actually played. A 10s absolute threshold alone is too permissive for
	// short episodes; explicit Completed from the playback engine wins.
	atEnd := duration > 0 && v.PositionMS > 0 &&
		(v.PositionMS*100 >= duration*97 || (v.PositionMS*100 >= duration*80 && duration-v.PositionMS <= 3000))
	finished := v.Completed || atEnd
	if cycle == 1 && v.PositionMS < pastPosition && duration > 0 && v.PositionMS*5 < duration {
		cycle = 0 // start of a deliberate repeat
	}
	if finished && cycle == 0 {
		pastCount++
		cycle = 1
	}
	if finished {
		pastCompleted = 1
	}
	context := strings.TrimSpace(v.ContextID)
	if context == "" {
		context = pastContext
	}
	// Written with every playback checkpoint: bookkeeping for the Home
	// cache key like the checkpoint itself (see execQuiet).
	_, err = s.execQuiet(`INSERT INTO listening_history
        (provider,account_id,media_id,context_id,position_ms,duration_ms,completed,play_count,cycle_completed,updated_at)
        VALUES (?,?,?,?,?,?,?,?,?,?)
        ON CONFLICT(provider,account_id,media_id) DO UPDATE SET
        context_id=excluded.context_id,position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,
        completed=excluded.completed,play_count=excluded.play_count,
        cycle_completed=excluded.cycle_completed,updated_at=excluded.updated_at`,
		v.Provider, v.AccountID, v.MediaID, context, v.PositionMS, duration, pastCompleted, pastCount, cycle, now.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListListeningHistory() ([]ListeningRecord, error) {
	return s.ListListeningHistoryForProfile("")
}
func (s *Store) ListListeningHistoryForProfile(profile string) ([]ListeningRecord, error) {
	return s.ListListeningHistoryWithPolicy(profile, false)
}

func (s *Store) ListListeningHistoryWithPolicy(profile string, audibleShared bool) ([]ListeningRecord, error) {
	filter, args := profileAccountFilter("account_id", profile, audibleShared)
	rows, err := s.db.Query(`SELECT provider,account_id,media_id,context_id,position_ms,duration_ms,completed,play_count
        FROM listening_history WHERE `+filter, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ListeningRecord{}
	for rows.Next() {
		var rec ListeningRecord
		var done int
		if err := rows.Scan(&rec.Provider, &rec.AccountID, &rec.MediaID, &rec.ContextID, &rec.PositionMS, &rec.DurationMS, &done, &rec.PlayCount); err != nil {
			return nil, err
		}
		rec.AccountID = ProfileProgressUnscopeAccount(profile, rec.AccountID)
		rec.Completed = done != 0
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (s *Store) ListeningOverrides() (map[string]string, error) {
	return s.ListeningOverridesForProfile("")
}
func (s *Store) ListeningOverridesForProfile(profile string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT media_key,status FROM listening_overrides`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var key, status string
		if err := rows.Scan(&key, &status); err != nil {
			return nil, err
		}
		if k, ok := visibleProfileListeningKey(profile, key); ok {
			result[k] = status
		}
	}
	return result, rows.Err()
}

func (s *Store) MarkListeningStatus(key, status string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 1024 {
		return fmt.Errorf("invalid media key")
	}
	if status != "" && status != "completed" && status != "unheard" {
		return fmt.Errorf("invalid listening status")
	}
	if status == "" {
		_, err := s.db.Exec(`DELETE FROM listening_overrides WHERE media_key=?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO listening_overrides(media_key,status,updated_at) VALUES(?,?,?)
        ON CONFLICT(media_key) DO UPDATE SET status=excluded.status,updated_at=excluded.updated_at`,
		key, status, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// Persist an automatically completed album independently of provider cache expiry,
// resume limits, and future replays.
func (s *Store) RememberCompletedAlbum(key string) error {
	if key == "" || len(key) > 1024 {
		return fmt.Errorf("invalid completed album key")
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO listening_album_completions(media_key,completed_at) VALUES(?,?)`,
		key, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// Forget an automatic completion when a now-available catalogue proves that
// additional chapters are unfinished. Manual overrides remain untouched.
func (s *Store) ForgetCompletedAlbum(key string) error {
	_, err := s.db.Exec(`DELETE FROM listening_album_completions WHERE media_key=?`, key)
	return err
}

func (s *Store) ListeningCompletedAlbums() (map[string]bool, error) {
	return s.ListeningCompletedAlbumsForProfile("")
}
func (s *Store) ListeningCompletedAlbumsForProfile(profile string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT media_key FROM listening_album_completions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if k, ok := visibleProfileListeningKey(profile, key); ok {
			result[k] = true
		}
	}
	return result, rows.Err()
}

// ListeningContext groups the actual recorded tracks/chapters, not favorites.
// One row represents a book, folder or individual episode for Admin reset.
type ListeningContext struct {
	Provider   string `json:"provider"`
	ContextID  string `json:"context_id"`
	Title      string `json:"title"`
	Tracks     int    `json:"tracks"`
	Completed  int    `json:"completed"`
	TotalKnown bool   `json:"total_known,omitempty"` // verified against the actual catalogue
}

func (s *Store) ListListeningContexts(limit int) ([]ListeningContext, error) {
	return s.ListListeningContextsForProfile("", limit)
}
func profileHistoryNamespace(profile string) (prefix, op string, err error) {
	if profile == "" {
		return profileProgressPrefix, "<>", nil
	}
	if !ValidParentalProfileID(profile) {
		return "", "", errors.New("invalid profile")
	}
	return profileProgressPrefix + profile + ":", "=", nil
}
func (s *Store) ListListeningContextsForProfile(profile string, limit int) ([]ListeningContext, error) {
	prefix, op, err := profileHistoryNamespace(profile)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.db.Query(`SELECT h.provider,
        CASE WHEN h.provider='ard-sounds' THEN h.media_id ELSE COALESCE(NULLIF(h.context_id,''),h.media_id) END AS context,
        CASE WHEN h.provider='ard-sounds'
          THEN COALESCE(MAX(NULLIF(p.title,'')),MAX(NULLIF(p.context_title,'')),MAX(h.media_id))
          ELSE COALESCE(MAX(NULLIF(p.context_title,'')),MAX(NULLIF(p.title,'')),COALESCE(NULLIF(h.context_id,''),h.media_id))
        END AS title,
        COUNT(DISTINCT h.media_id) AS tracks,
        COUNT(DISTINCT CASE WHEN h.completed=1 THEN h.media_id END) AS completed
        FROM listening_history h
        LEFT JOIN playback_progress p ON p.provider=h.provider AND p.account_id=h.account_id AND p.media_id=h.media_id
        WHERE substr(h.account_id,1,?)`+op+`? GROUP BY h.provider,context ORDER BY MAX(h.updated_at) DESC LIMIT ?`, len(prefix), prefix, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ListeningContext, 0)
	seen := make(map[string]bool)
	for rows.Next() {
		var item ListeningContext
		if err = rows.Scan(&item.Provider, &item.ContextID, &item.Title, &item.Tracks, &item.Completed); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, item)
		seen[item.Provider+"\x00"+item.ContextID] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// A title can be manually marked before it has ever played. Include
	// these entries too, otherwise Admin could not reset them individually.
	overrides, err := s.ListeningOverridesForProfile(profile)
	if err != nil {
		return nil, err
	}
	completed, err := s.ListeningCompletedAlbumsForProfile(profile)
	if err != nil {
		return nil, err
	}
	for key := range overrides {
		source, id, ok := listeningContextFromFavoriteKey(key)
		if !ok || seen[source+"\x00"+id] || len(out) >= limit {
			continue
		}
		done := 0
		if overrides[key] == "completed" {
			done = 1
		}
		out = append(out, ListeningContext{Provider: source, ContextID: id, Title: id, Tracks: 1, Completed: done})
		seen[source+"\x00"+id] = true
	}
	for key := range completed {
		source, id, ok := listeningContextFromFavoriteKey(key)
		if !ok || seen[source+"\x00"+id] || len(out) >= limit {
			continue
		}
		out = append(out, ListeningContext{Provider: source, ContextID: id, Title: id, Tracks: 1, Completed: 1})
		seen[source+"\x00"+id] = true
	}
	return out, nil
}

// ResetListeningHistory removes only listening metadata; playback_progress,
// provider credentials, recordings and downloaded photos remain untouched.
// The same lock as SaveProgress prevents a checkpoint from racing the reset.
func (s *Store) ResetListeningHistory(provider, contextID string) (int64, error) {
	return s.ResetListeningHistoryForProfile("", provider, contextID)
}
func (s *Store) ResetListeningHistoryForProfile(profile, provider, contextID string) (int64, error) {
	prefix, op, err := profileHistoryNamespace(profile)
	if err != nil {
		return 0, err
	}
	provider = strings.TrimSpace(provider)
	contextID = strings.TrimSpace(contextID)
	if (provider == "") != (contextID == "") {
		return 0, errors.New("provider and context_id must be provided together")
	}
	if len(provider) > 128 || len(contextID) > 1024 {
		return 0, errors.New("invalid listening context")
	}
	s.progressSaveMu.Lock()
	defer s.progressSaveMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var affected int64
	if provider == "" {
		var result sql.Result
		result, err = tx.Exec(`DELETE FROM listening_history WHERE substr(account_id,1,?)`+op+`?`, len(prefix), prefix)
		if err == nil {
			affected, err = result.RowsAffected()
		}
		if err != nil {
			return 0, err
		}
		for _, table := range []string{"listening_overrides", "listening_album_completions"} {
			if _, err = tx.Exec("DELETE FROM "+table+" WHERE substr(media_key,1,?)"+op+"?", len(prefix), prefix); err != nil {
				return 0, err
			}
		}
	} else {
		// ARD Sounds episodes share a show context but must be reset separately.
		// Other providers retain their album/folder-wide reset semantics.
		result, execErr := tx.Exec(`DELETE FROM listening_history WHERE provider=? AND substr(account_id,1,?)`+op+`? AND
            (CASE WHEN provider='ard-sounds' THEN media_id ELSE COALESCE(NULLIF(context_id,''),media_id) END)=?`, provider, len(prefix), prefix, contextID)
		if execErr != nil {
			return 0, execErr
		}
		affected, err = result.RowsAffected()
		if err != nil {
			return 0, err
		}

		var removedMarks int64
		// Album and track badges may have explicit overrides and sticky
		// completion flags. Identify them by their stable favorite keys,
		// never by SQL LIKE (folder IDs may contain '%' or '_').
		for _, table := range []string{"listening_overrides", "listening_album_completions"} {
			column := "media_key"
			rows, queryErr := tx.Query("SELECT " + column + " FROM " + table)
			if queryErr != nil {
				return 0, queryErr
			}
			var keys []string
			for rows.Next() {
				var key string
				if err = rows.Scan(&key); err != nil {
					rows.Close()
					return 0, err
				}
				if visible, ok := visibleProfileListeningKey(profile, key); ok && listeningKeyBelongsToContext(visible, provider, contextID) && ((profile == "" && !strings.HasPrefix(key, profileProgressPrefix)) || (profile != "" && strings.HasPrefix(key, prefix))) {
					keys = append(keys, key)
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return 0, err
			}
			for _, key := range keys {
				if _, err = tx.Exec("DELETE FROM "+table+" WHERE media_key=?", key); err != nil {
					return 0, err
				}
				removedMarks++
			}
		}
		if affected == 0 && removedMarks == 0 {
			return 0, errors.New("unknown listening context")
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return affected, nil
}

// Map favorite keys back to the same recording scope as SaveProgress.
func listeningContextFromFavoriteKey(key string) (provider, contextID string, ok bool) {
	parts := strings.SplitN(key, "|", 3)
	if len(parts) != 3 || parts[2] == "" {
		return "", "", false
	}
	provider = parts[0]
	switch provider {
	case "local-library":
		provider = "local"
	case "nas-library":
		provider = "nas"
	case "usb-library":
		provider = "usb"
	}
	contextID = parts[2]
	if parts[1] == "local-track" {
		if idx := strings.LastIndex(contextID, "#"); idx > 0 {
			contextID = contextID[:idx]
		}
	}
	return provider, contextID, true
}

func listeningKeyBelongsToContext(key, provider, contextID string) bool {
	chunks := strings.SplitN(key, "|", 3)
	if len(chunks) != 3 {
		return false
	}
	source, kind, id := chunks[0], chunks[1], chunks[2]
	belongs := source == provider ||
		(provider == "local" && source == "local-library") ||
		(provider == "nas" && source == "nas-library") ||
		(provider == "usb" && source == "usb-library")
	if !belongs {
		return false
	}
	if id == contextID {
		return true
	}
	// Local track keys embed the album folder before their chapter number.
	return kind == "local-track" && strings.HasPrefix(id, contextID+"#")
}
