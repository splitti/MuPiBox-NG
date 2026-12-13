package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AudibleMinSyncPositionMS mirrors the 5 s resume threshold used everywhere
// else: shorter checkpoints are never resumed and therefore never pushed.
const AudibleMinSyncPositionMS = 5000

// AudiblePendingPosition is a local Audible checkpoint that has not reached
// the Audible account yet.
type AudiblePendingPosition struct {
	ASIN    string
	LocalMS int64
	CloudMS int64
}

// AudibleCloudPosition returns the last position known to be stored in the
// Audible account for asin -- pushed by this box or imported from Audible.
// found=false means the box has no knowledge yet (e.g. right after the
// upgrade that introduced this table, or after a restore).
func (s *Store) AudibleCloudPosition(asin string) (positionMS int64, found bool, err error) {
	err = s.db.QueryRow(`SELECT position_ms FROM audible_cloud_positions WHERE asin=?`, strings.TrimSpace(asin)).Scan(&positionMS)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return positionMS, true, nil
}

// SetAudibleCloudPosition records the position Audible now holds for asin.
func (s *Store) SetAudibleCloudPosition(asin string, positionMS int64) error {
	return s.SetAudibleCloudPositions(map[string]int64{asin: positionMS})
}

// SetAudibleCloudPositions records several cloud positions in one
// transaction. Unchanged values are not rewritten, so the periodic library
// sync does not touch the SD card for books nobody listened to.
func (s *Store) SetAudibleCloudPositions(values map[string]int64) error {
	if len(values) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for asin, positionMS := range values {
		asin = strings.TrimSpace(asin)
		if asin == "" {
			continue
		}
		res, err := tx.Exec(`INSERT INTO audible_cloud_positions(asin,position_ms,updated_at) VALUES(?,?,?)
 ON CONFLICT(asin) DO UPDATE SET position_ms=excluded.position_ms,updated_at=excluded.updated_at
 WHERE audible_cloud_positions.position_ms<>excluded.position_ms`, asin, max(0, positionMS), now)
		if err != nil {
			return err
		}
		s.countQuiet(res) // sync bookkeeping, never shown
	}
	return tx.Commit()
}

// PendingAudiblePositions lists unfinished local Audible checkpoints of at
// least AudibleMinSyncPositionMS that differ from the last known cloud
// position, newest change first (the book just played matters most when a
// shutdown leaves time for a single push). Checkpoints without any cloud knowledge are
// deliberately excluded: their state is decided once by the next library
// sync (importAudibleProgress), never by blindly pushing an old local value.
func (s *Store) PendingAudiblePositions(limit int) ([]AudiblePendingPosition, error) {
	enabled, err := s.resumePositionsEnabled()
	if err != nil || !enabled {
		return nil, err
	}
	if limit < 1 {
		limit = 1
	}
	rows, err := s.db.Query(`SELECT p.media_id,p.position_ms,c.position_ms FROM playback_progress p
 JOIN audible_cloud_positions c ON c.asin=p.media_id
 WHERE p.provider='audible' AND p.account_id='' AND p.completed=0 AND p.position_ms>=? AND p.position_ms<>c.position_ms
 ORDER BY p.updated_at DESC LIMIT ?`, AudibleMinSyncPositionMS, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AudiblePendingPosition
	for rows.Next() {
		var p AudiblePendingPosition
		if err = rows.Scan(&p.ASIN, &p.LocalMS, &p.CloudMS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AudibleCloudPositions returns every known cloud position, for the library
// sync that compares hundreds of books at once.
func (s *Store) AudibleCloudPositions() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT asin,position_ms FROM audible_cloud_positions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var asin string
		var positionMS int64
		if err = rows.Scan(&asin, &positionMS); err != nil {
			return nil, err
		}
		out[asin] = positionMS
	}
	return out, rows.Err()
}
