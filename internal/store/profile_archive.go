package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
)

// ProfileArchiveData is the existing profile-owned schema, not a second
// database format. The server validates and maps portable references before
// import; only a new, inactive named profile may be created.
const MaxProfileArchiveRows = 5000

type ProfileArchiveHistory struct {
	ListeningRecord
	CycleCompleted bool   `json:"cycle_completed"`
	UpdatedAt      string `json:"updated_at"`
}
type ArchiveFavorite = profileFavoriteEntry
type ProfileArchiveData struct {
	Favorites   []profileFavoriteEntry  `json:"favorites"`
	Progress    []Progress              `json:"progress"`
	History     []ProfileArchiveHistory `json:"history"`
	Overrides   map[string]string       `json:"overrides"`
	Completions map[string]string       `json:"completions"`
	// Audiobooks are positions in Audiobookshelf books. Versions without them
	// reject an archive that has the field, so it is left out when empty.
	Audiobooks map[string]AudiobookPosition `json:"audiobooks,omitempty"`
}

func (s *Store) ExportProfileData(id string) (ProfileArchiveData, error) {
	out := ProfileArchiveData{Overrides: map[string]string{}, Completions: map[string]string{}}
	if !ValidParentalProfileID(id) {
		return out, errors.New("invalid profile")
	}
	s.progressSaveMu.Lock()
	defer s.progressSaveMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRow("SELECT value FROM settings WHERE key=?", profileFavoritesKey(id)).Scan(&raw)
	if err == nil {
		out.Favorites, err = decodeProfileFavorites(raw)
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return out, err
	}
	books, err := audiobookPositionsTx(tx)
	if err != nil {
		return out, err
	}
	out.Audiobooks = books[id]
	prefix := profileProgressPrefix + id + ":"
	rows, err := tx.Query(`SELECT provider,account_id,media_id,position_ms,duration_ms,context_id,item_index,completed,title,subtitle,cover,context_title,updated_at FROM playback_progress WHERE substr(account_id,1,?)=? LIMIT ?`, len(prefix), prefix, MaxProfileArchiveRows+1)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v Progress
		var stamp string
		if err = rows.Scan(&v.Provider, &v.AccountID, &v.MediaID, &v.PositionMS, &v.DurationMS, &v.ContextID, &v.ItemIndex, &v.Completed, &v.Title, &v.Subtitle, &v.Cover, &v.ContextTitle, &stamp); err != nil {
			rows.Close()
			return out, err
		}
		v.AccountID = strings.TrimPrefix(v.AccountID, prefix)
		v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		out.Progress = append(out.Progress, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.Query(`SELECT provider,account_id,media_id,context_id,position_ms,duration_ms,completed,play_count,cycle_completed,updated_at FROM listening_history WHERE substr(account_id,1,?)=? LIMIT ?`, len(prefix), prefix, MaxProfileArchiveRows+1)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v ProfileArchiveHistory
		if err = rows.Scan(&v.Provider, &v.AccountID, &v.MediaID, &v.ContextID, &v.PositionMS, &v.DurationMS, &v.Completed, &v.PlayCount, &v.CycleCompleted, &v.UpdatedAt); err != nil {
			rows.Close()
			return out, err
		}
		v.AccountID = strings.TrimPrefix(v.AccountID, prefix)
		out.History = append(out.History, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	for _, spec := range []struct {
		table, col string
		dest       map[string]string
	}{{"listening_overrides", "status", out.Overrides}, {"listening_album_completions", "completed_at", out.Completions}} {
		rows, err = tx.Query("SELECT media_key,"+spec.col+" FROM "+spec.table+" WHERE substr(media_key,1,?)=? LIMIT ?", len(prefix), prefix, MaxProfileArchiveRows+1)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var key, value string
			if err = rows.Scan(&key, &value); err != nil {
				rows.Close()
				return out, err
			}
			spec.dest[strings.TrimPrefix(key, prefix)] = value
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
	}
	if err = out.Validate(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func validArchiveMediaRef(provider, account, media, context string, pos, duration int64) bool {
	return ProfileLocalProvider(provider) && len(account) <= 256 && !strings.ContainsAny(account, "\x00\r\n") && !strings.HasPrefix(account, profileProgressPrefix) && media != "" && len(media) <= 1024 && len(context) <= 2048 && pos >= 0 && duration >= 0 && pos <= 315360000000 && duration <= 315360000000 && !strings.ContainsAny(media+context, "\x00\r\n")
}
func (d ProfileArchiveData) Validate() error {
	if len(d.Favorites) > 500 || len(d.Progress) > MaxProfileArchiveRows || len(d.History) > MaxProfileArchiveRows || len(d.Overrides) > MaxProfileArchiveRows || len(d.Completions) > MaxProfileArchiveRows {
		return errors.New("profile archive exceeds row limits")
	}
	if len(d.Audiobooks) > absMaxPositions {
		return errors.New("profile archive exceeds row limits")
	}
	for id, v := range d.Audiobooks {
		if id == "" || len(id) > 256 || strings.ContainsAny(id, "/\\\x00\r\n") || len(v.Title) > 1000 || len(v.Library) > 256 ||
			!(v.Current >= 0 && v.Current <= 315360000) || !(v.Duration >= 0 && v.Duration <= 315360000) || v.At <= 0 {
			return errors.New("invalid audiobook position")
		}
	}
	seen := map[string]bool{}
	for _, f := range d.Favorites {
		if f.Key == "" || len(f.Key) > 1024 || len(f.ItemJSON) > 16384 || !json.Valid([]byte(f.ItemJSON)) || seen[f.Key] {
			return errors.New("invalid profile favorite")
		}
		seen[f.Key] = true
	}
	seen = map[string]bool{}
	for _, v := range d.Progress {
		k := v.Provider + "\x00" + v.AccountID + "\x00" + v.MediaID
		if !validArchiveMediaRef(v.Provider, v.AccountID, v.MediaID, v.ContextID, v.PositionMS, v.DurationMS) || v.ItemIndex < 0 || v.ItemIndex > 100000 || len(v.Title) > 1000 || len(v.Subtitle) > 1000 || len(v.ContextTitle) > 1000 || len(v.Cover) > 2048 || v.UpdatedAt.IsZero() || seen[k] {
			return errors.New("invalid profile progress")
		}
		seen[k] = true
	}
	seen = map[string]bool{}
	for _, v := range d.History {
		k := v.Provider + "\x00" + v.AccountID + "\x00" + v.MediaID
		if !validArchiveMediaRef(v.Provider, v.AccountID, v.MediaID, v.ContextID, v.PositionMS, v.DurationMS) || v.PlayCount < 0 || v.PlayCount > 1000000 || seen[k] {
			return errors.New("invalid listening history")
		}
		if _, err := time.Parse(time.RFC3339Nano, v.UpdatedAt); err != nil {
			return errors.New("invalid history timestamp")
		}
		seen[k] = true
	}
	for k, v := range d.Overrides {
		if len(k) > 1024 || ProfileListeningKey("archive", k) == k || (v != "completed" && v != "unheard") {
			return errors.New("invalid listening override")
		}
	}
	for k, v := range d.Completions {
		if len(k) > 1024 || ProfileListeningKey("archive", k) == k {
			return errors.New("invalid completion")
		}
		if _, err := time.Parse(time.RFC3339Nano, v); err != nil {
			return errors.New("invalid completion timestamp")
		}
	}
	return nil
}
func (s *Store) RestoreProfileData(state ParentalRuntimeState, id string, d ProfileArchiveData, libs ChildLibraries) error {
	if !ValidParentalProfileID(id) || state.ActiveProfile == id {
		return errors.New("restore requires a new inactive profile")
	}
	p, ok := state.Profiles[id]
	if !ok {
		return errors.New("missing profile")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if err := d.Validate(); err != nil {
		return err
	}
	s.progressSaveMu.Lock()
	defer s.progressSaveMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous string
	err = tx.QueryRow("SELECT value FROM settings WHERE key=?", parentalRuntimeSettingKey).Scan(&previous)
	if err == nil {
		var old ParentalRuntimeState
		if json.Unmarshal([]byte(previous), &old) != nil {
			return errors.New("invalid existing profile runtime")
		}
		if _, exists := old.Profiles[id]; exists {
			return errors.New("destination profile already exists")
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	normalized := NormalizeParentalRuntime(state)
	raw, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	if previous != "" {
		raw = preserveUnknownJSON([]byte(previous), raw, reflect.TypeOf(normalized))
	}
	if _, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at", parentalRuntimeSettingKey, string(raw), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if err = insertProfileDataTx(tx, id, d); err != nil {
		return err
	}
	if err = saveChildLibrariesTx(tx, libs); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveBinnedChild puts a child a restored backup did not know into the bin.
func (s *Store) SaveBinnedChild(libs ChildLibraries, id string, d ProfileArchiveData) error {
	if err := d.Validate(); err != nil {
		return err
	}
	s.progressSaveMu.Lock()
	defer s.progressSaveMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = insertProfileDataTx(tx, id, d); err != nil {
		return err
	}
	if err = saveChildLibrariesTx(tx, libs); err != nil {
		return err
	}
	return tx.Commit()
}

// insertProfileDataTx rejects orphaned data as well as an existing profile
// namespace.
func insertProfileDataTx(tx *sql.Tx, id string, d ProfileArchiveData) error {
	var count int
	if err := tx.QueryRow("SELECT count(*) FROM settings WHERE key=?", profileFavoritesKey(id)).Scan(&count); err != nil || count != 0 {
		return errors.New("destination favorites already exist or unavailable")
	}
	prefix := profileProgressPrefix + id + ":"
	for _, table := range []string{"playback_progress", "listening_history"} {
		if err := tx.QueryRow("SELECT count(*) FROM "+table+" WHERE substr(account_id,1,?)=?", len(prefix), prefix).Scan(&count); err != nil || count != 0 {
			return errors.New("destination media namespace already exists or unavailable")
		}
	}
	for _, table := range []string{"listening_overrides", "listening_album_completions"} {
		if err := tx.QueryRow("SELECT count(*) FROM "+table+" WHERE substr(media_key,1,?)=?", len(prefix), prefix).Scan(&count); err != nil || count != 0 {
			return errors.New("destination listening namespace already exists or unavailable")
		}
	}
	data, err := json.Marshal(d.Favorites)
	if err != nil || len(data) > 12*1024*1024 {
		return errors.New("invalid profile favorites")
	}
	if _, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)", profileFavoritesKey(id), string(data), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	for _, v := range d.Progress {
		if _, err = tx.Exec(`INSERT INTO playback_progress(provider,account_id,media_id,position_ms,duration_ms,context_id,item_index,completed,title,subtitle,cover,context_title,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, v.Provider, prefix+v.AccountID, v.MediaID, v.PositionMS, v.DurationMS, v.ContextID, v.ItemIndex, v.Completed, v.Title, v.Subtitle, v.Cover, v.ContextTitle, v.UpdatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for _, v := range d.History {
		if _, err = tx.Exec(`INSERT INTO listening_history(provider,account_id,media_id,context_id,position_ms,duration_ms,completed,play_count,cycle_completed,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, v.Provider, prefix+v.AccountID, v.MediaID, v.ContextID, v.PositionMS, v.DurationMS, v.Completed, v.PlayCount, v.CycleCompleted, v.UpdatedAt); err != nil {
			return err
		}
	}
	for k, v := range d.Overrides {
		if _, err = tx.Exec("INSERT INTO listening_overrides(media_key,status,updated_at) VALUES(?,?,?)", prefix+k, v, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for k, v := range d.Completions {
		if _, err = tx.Exec("INSERT INTO listening_album_completions(media_key,completed_at) VALUES(?,?)", prefix+k, v); err != nil {
			return err
		}
	}
	if len(d.Audiobooks) > 0 {
		all, err := audiobookPositionsTx(tx)
		if err != nil {
			return err
		}
		if len(all[id]) > 0 {
			return errors.New("destination audiobook positions already exist")
		}
		books := map[string]AudiobookPosition{}
		for book, v := range d.Audiobooks {
			// An archive is a copy of the past, nothing to tell the server.
			v.Pending = false
			books[book] = v
		}
		all[id] = books
		if err := saveAudiobookPositionsTx(tx, all); err != nil {
			return err
		}
	}
	return nil
}
