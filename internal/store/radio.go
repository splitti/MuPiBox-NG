package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RadioStation binds an admin-added internet-radio station to a navigation
// row -- the radio equivalent of SpotifyContentItem, kept as its own type/
// table rather than folded into a shared "provider content item" (see the
// migration-7 comment in store.go). Name is what the admin typed when
// adding the station; DisplayName is the user-editable label shown in the
// UI, kept separate so a later rename never has to touch StreamURL.
type RadioStation struct {
	ID          string `json:"id"`
	RowID       string `json:"row_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	StreamURL   string `json:"stream_url"`
	SortOrder   int    `json:"sort_order"`
	CreatedAt   string `json:"created_at"`
	// ArtworkURL/ArtworkCachePath mirror SpotifyContentItem's fields
	// exactly (see internal/artwork): ArtworkURL is the admin-supplied
	// remote logo, ArtworkCachePath the locally-servable path once
	// cached.
	ArtworkURL       string `json:"artwork_url,omitempty"`
	ArtworkCachePath string `json:"artwork_cache_path,omitempty"`
}

// InsertRadioStation appends a new station to the end of its row
// (sort_order = current max + 1). Unlike a Spotify content item (whose id
// is derived from Spotify's own provider_type+provider_id), a radio
// station has no external catalog identity to derive one from, so a
// random id is generated here -- same mechanism as GetOrCreateBoxID's
// UUID v4, chosen so editing display_name/stream_url later never changes
// the station's identity (RFID bindings, TTS jobs keep pointing at the
// same id).
func (s *Store) InsertRadioStation(rowID string, station RadioStation) (RadioStation, error) {
	if !validID.MatchString(rowID) {
		return RadioStation{}, fmt.Errorf("invalid row_id %q", rowID)
	}
	if strings.TrimSpace(station.StreamURL) == "" {
		return RadioStation{}, errors.New("stream_url is required")
	}
	if strings.TrimSpace(station.DisplayName) == "" {
		station.DisplayName = station.Name
	}
	if strings.TrimSpace(station.DisplayName) == "" {
		return RadioStation{}, errors.New("display_name is required")
	}
	stationUUID, err := newUUIDv4()
	if err != nil {
		return RadioStation{}, fmt.Errorf("generate radio station id: %w", err)
	}
	station.ID = "radio-" + stationUUID
	station.RowID = rowID
	station.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	var maxOrder sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(sort_order) FROM radio_stations WHERE row_id=?`, station.RowID).Scan(&maxOrder); err != nil {
		return RadioStation{}, err
	}
	station.SortOrder = int(maxOrder.Int64) + 1
	_, err = s.db.Exec(`INSERT INTO radio_stations(id,row_id,name,display_name,stream_url,sort_order,created_at,artwork_url,artwork_cache_path)
 VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET row_id=excluded.row_id,name=excluded.name,stream_url=excluded.stream_url`,
		station.ID, station.RowID, station.Name, station.DisplayName, station.StreamURL, station.SortOrder, station.CreatedAt, station.ArtworkURL, station.ArtworkCachePath)
	if err != nil {
		return RadioStation{}, err
	}
	return station, nil
}

// UpdateRadioStationArtwork records the outcome of an artwork cache attempt
// (see internal/artwork). cachePath is empty when caching failed or is
// still pending -- callers then keep serving artworkURL/a placeholder,
// never treat this as an error that touches the station itself.
func (s *Store) UpdateRadioStationArtwork(id, artworkURL, cachePath string) error {
	_, err := s.db.Exec(`UPDATE radio_stations SET artwork_url=?, artwork_cache_path=? WHERE id=?`, artworkURL, cachePath, id)
	return err
}

func (s *Store) ListRadioStations(rowID string) ([]RadioStation, error) {
	rows, err := s.db.Query(`SELECT id,row_id,name,display_name,stream_url,sort_order,created_at,artwork_url,artwork_cache_path
 FROM radio_stations WHERE row_id=? ORDER BY sort_order`, rowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RadioStation{}
	for rows.Next() {
		var st RadioStation
		if err := rows.Scan(&st.ID, &st.RowID, &st.Name, &st.DisplayName, &st.StreamURL, &st.SortOrder, &st.CreatedAt, &st.ArtworkURL, &st.ArtworkCachePath); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// UpdateRadioStation updates the admin-editable fields (display_name and,
// unlike a Spotify item's immutable provider link, stream_url -- a station
// is just a name+URL the admin typed in, not tied to an external catalog
// entry, so both are expected to be correctable after the fact).
func (s *Store) UpdateRadioStation(id, displayName, streamURL string) error {
	if strings.TrimSpace(displayName) == "" {
		return errors.New("display_name is required")
	}
	if strings.TrimSpace(streamURL) == "" {
		return errors.New("stream_url is required")
	}
	result, err := s.db.Exec(`UPDATE radio_stations SET display_name=?, stream_url=? WHERE id=?`, displayName, streamURL, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return fmt.Errorf("radio station %q not found", id)
	}
	return nil
}

func (s *Store) DeleteRadioStation(id string) error {
	_, err := s.db.Exec(`DELETE FROM radio_stations WHERE id=?`, id)
	return err
}

// GetRadioStationByID looks up one station by its full id (used before
// deletion so the caller can clean up its cached artwork file, and to
// resolve a "radio-station" PlaybackTarget/RFID binding to a stream URL).
func (s *Store) GetRadioStationByID(id string) (RadioStation, bool, error) {
	row := s.db.QueryRow(`SELECT id,row_id,name,display_name,stream_url,sort_order,created_at,artwork_url,artwork_cache_path
 FROM radio_stations WHERE id=?`, id)
	var st RadioStation
	err := row.Scan(&st.ID, &st.RowID, &st.Name, &st.DisplayName, &st.StreamURL, &st.SortOrder, &st.CreatedAt, &st.ArtworkURL, &st.ArtworkCachePath)
	if errors.Is(err, sql.ErrNoRows) {
		return RadioStation{}, false, nil
	}
	if err != nil {
		return RadioStation{}, false, err
	}
	return st, true, nil
}

// ListAllRadioStations returns every station across every row, for the
// bulk TTS registration walk (mirrors ListAllSpotifyContentItems).
func (s *Store) ListAllRadioStations() ([]RadioStation, error) {
	rows, err := s.db.Query(`SELECT id,row_id,name,display_name,stream_url,sort_order,created_at,artwork_url,artwork_cache_path FROM radio_stations ORDER BY row_id,sort_order`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RadioStation{}
	for rows.Next() {
		var st RadioStation
		if err := rows.Scan(&st.ID, &st.RowID, &st.Name, &st.DisplayName, &st.StreamURL, &st.SortOrder, &st.CreatedAt, &st.ArtworkURL, &st.ArtworkCachePath); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
