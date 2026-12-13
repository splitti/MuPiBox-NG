package store

import (
	"errors"
	"strings"
	"time"
)

// HiddenSpotifyArtistAlbums are explicit user preferences, not cached Spotify
// metadata. Keep these across catalog refreshes and backups.
func (s *Store) HiddenSpotifyArtistAlbums(artistID string) (map[string]bool, error) {
	if artistID == "" || len(artistID) > 128 {
		return nil, errors.New("invalid Spotify artist")
	}
	rows, err := s.db.Query(`SELECT album_key FROM spotify_artist_album_exclusions WHERE artist_id=?`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hidden := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		hidden[id] = true
	}
	return hidden, rows.Err()
}

// ReplaceHiddenSpotifyArtistAlbums saves a complete selection atomically.
func (s *Store) ReplaceHiddenSpotifyArtistAlbums(artistID string, keys []string) error {
	if artistID == "" || len(artistID) > 128 || len(keys) > 2000 {
		return errors.New("invalid Spotify artist exclusions")
	}
	unique := map[string]bool{}
	for _, id := range keys {
		if id == "" || len(id) > 128 || strings.TrimSpace(id) != id {
			return errors.New("invalid Spotify album key")
		}
		unique[id] = true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM spotify_artist_album_exclusions WHERE artist_id=?`, artistID); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for id := range unique {
		if _, err = tx.Exec(`INSERT INTO spotify_artist_album_exclusions(artist_id,album_key,created_at) VALUES(?,?,?)`, artistID, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
