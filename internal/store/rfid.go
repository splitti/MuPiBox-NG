package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RFIDBinding maps one physical card (TagUID) to an existing media/
// navigation target. It deliberately stores only a reference (TargetType +
// TargetID), never a copy of Spotify metadata or navigation content --
// resolving a binding at scan time always re-reads the current
// navigation/media/Spotify state (see docs "RFID speichert eine Referenz").
type RFIDBinding struct {
	ID         string    `json:"id"`
	ReaderID   string    `json:"reader_id,omitempty"`
	TagUID     string    `json:"tag_uid"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func validRFIDTargetType(t string) bool {
	switch t {
	case "local-folder", "navigation-row", "spotify-artist", "spotify-album", "spotify-playlist", "radio-station", "ard-sounds-episode", "audible-book", "player-action", "reward-daily-time", "community-app", "audiobookshelf-book", "jellyfin-item", "local-artist":
		return true
	default:
		return false
	}
}

// bindableRFIDTargetTypes are the target types a NEW binding (or a
// retarget of an existing one) may use. "spotify-artist" is deliberately
// excluded: an artist is a browse container, not a unique playback target
// (see docs "Artist ist kein eindeutiges Playback-Ziel"). It stays in
// validRFIDTargetType above so a binding created before this rule existed
// keeps reading, resolving and playing back exactly as before -- only
// creating/retargeting a binding TO an artist is now rejected.
var bindableRFIDTargetTypes = map[string]bool{
	"local-folder": true, "navigation-row": true, "spotify-album": true, "spotify-playlist": true, "radio-station": true, "ard-sounds-episode": true, "audible-book": true, "player-action": true, "reward-daily-time": true, "community-app": true,
	"audiobookshelf-book": true,
	"jellyfin-item":       true,
	"local-artist":        true,
}

// BindableRFIDTargetType reports whether target type t may be used for a
// new RFID binding. Exported so the server layer's capability model
// (internal/server's MediaCapabilities) derives CanBindRFID from this same
// single source of truth instead of duplicating the artist exclusion.
func BindableRFIDTargetType(t string) bool {
	return bindableRFIDTargetTypes[t]
}

// normalizeTagUID strips whitespace and the common human-entered UID
// separators (':' and '-', e.g. an admin pasting "A1:B2:C3" into the
// learn-mode UI) and uppercases the rest, but -- unlike a permissive
// strip-everything-unknown approach -- does NOT silently discard other
// characters: anything left over that is not a hex digit makes ok=false,
// so garbage input is rejected rather than quietly mangled into a
// different, unintended UID (see docs "Input-Härtung": erlaubtes/
// normalisiertes Format, not "best effort" parsing).
func normalizeTagUID(raw string) (normalized string, ok bool) {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	stripped := strings.NewReplacer(" ", "", ":", "", "-", "").Replace(raw)
	if stripped == "" {
		return "", false
	}
	for _, r := range stripped {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'F')) {
			return "", false
		}
	}
	return stripped, true
}

func validateRFIDBindingInput(tagUID, targetType, targetID string) (string, error) {
	normalized, ok := normalizeTagUID(tagUID)
	if !ok {
		return "", errors.New("tag_uid must be hex digits (optionally separated by '-' or ':')")
	}
	if len(normalized) > 40 {
		return "", errors.New("tag_uid is too long")
	}
	tagUID = normalized
	if !validRFIDTargetType(targetType) {
		return "", fmt.Errorf("invalid target_type %q", targetType)
	}
	if !BindableRFIDTargetType(targetType) {
		return "", fmt.Errorf("target_type %q cannot be used for a new rfid binding (not a unique playback target)", targetType)
	}
	if strings.TrimSpace(targetID) == "" {
		return "", errors.New("target_id is required")
	}
	return tagUID, nil
}

// ErrRFIDTagAlreadyBound is returned when a card is already bound to another
// medium; the admin API answers it with 409 so the portal can say so in the
// box language instead of showing the raw error.
var ErrRFIDTagAlreadyBound = errors.New("already bound")

// CreateRFIDBinding stores a new tag->target binding (the "Zuordnung
// speichern" step of the learn-mode workflow). Fails with a clear error if
// tag_uid is already bound -- callers that want "teach again to
// re-target" must go through UpdateRFIDBinding instead, so a card can never
// silently end up bound to two conflicting targets (see docs "Eindeutigkeit
// sauber definieren").
func (s *Store) CreateRFIDBinding(readerID, tagUID, targetType, targetID string) (RFIDBinding, error) {
	tagUID, err := validateRFIDBindingInput(tagUID, targetType, targetID)
	if err != nil {
		return RFIDBinding{}, err
	}
	now := time.Now().UTC()
	id := "rfid-" + tagUID
	tx, err := s.db.Begin()
	if err != nil {
		return RFIDBinding{}, err
	}
	defer tx.Rollback()
	if err := rfidTagFree(tx, tagUID, ""); err != nil {
		return RFIDBinding{}, err
	}
	if _, err := tx.Exec(`DELETE FROM rfid_images WHERE tag_uid=?`, tagUID); err != nil {
		return RFIDBinding{}, err
	}
	if _, err := tx.Exec(`DELETE FROM rfid_oled_images WHERE tag_uid=?`, tagUID); err != nil {
		return RFIDBinding{}, err
	}
	_, err = tx.Exec(`INSERT INTO `+rfidTable(targetType)+`(`+rfidColumns+`) VALUES(?,?,?,?,?,?,?)`,
		id, nullableString(readerID), tagUID, targetType, targetID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return RFIDBinding{}, err
	}
	if err := tx.Commit(); err != nil {
		return RFIDBinding{}, err
	}
	return RFIDBinding{ID: id, ReaderID: readerID, TagUID: tagUID, TargetType: targetType, TargetID: targetID, CreatedAt: now, UpdatedAt: now}, nil
}

func nullableString(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

// UpdateRFIDBinding changes an existing binding's target (re-teaching a
// card to point somewhere else), identified by id. TagUID itself is
// immutable once created -- re-pointing a physical card to a new target
// updates the SAME row, it never creates a second binding for that UID.
func (s *Store) UpdateRFIDBinding(id, targetType, targetID string) (RFIDBinding, error) {
	if !validRFIDTargetType(targetType) {
		return RFIDBinding{}, fmt.Errorf("invalid target_type %q", targetType)
	}
	if !BindableRFIDTargetType(targetType) {
		return RFIDBinding{}, fmt.Errorf("target_type %q cannot be used for a new rfid binding (not a unique playback target)", targetType)
	}
	if strings.TrimSpace(targetID) == "" {
		return RFIDBinding{}, errors.New("target_id is required")
	}
	return s.moveRFIDBinding(id, "", targetType, targetID)
}

// RebindRFIDBinding moves an existing binding to a different physical card
// and sets its target in one step ("Ändern" with a newly scanned card). The
// id follows the tag ("rfid-<uid>") so a later binding of the old card does
// not collide with it. A card that already belongs to another binding is
// refused with ErrRFIDTagAlreadyBound; nothing is changed then.
func (s *Store) RebindRFIDBinding(id, tagUID, targetType, targetID string) (RFIDBinding, error) {
	tagUID, err := validateRFIDBindingInput(tagUID, targetType, targetID)
	if err != nil {
		return RFIDBinding{}, err
	}
	return s.moveRFIDBinding(id, tagUID, targetType, targetID)
}

func (s *Store) moveRFIDBinding(id, tagUID, targetType, targetID string) (RFIDBinding, error) {
	old, err := s.GetRFIDBindingByID(id)
	if err != nil {
		old = RFIDBinding{}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return RFIDBinding{}, err
	}
	defer tx.Rollback()
	newID, err := moveRFIDBindingTx(tx, id, tagUID, targetType, targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return RFIDBinding{}, fmt.Errorf("rfid binding %q not found", id)
	}
	if err != nil {
		return RFIDBinding{}, err
	}
	if err := tx.Commit(); err != nil {
		return RFIDBinding{}, err
	}
	moved, err := s.GetRFIDBindingByID(newID)
	if err != nil {
		return RFIDBinding{}, err
	}
	return moved, s.followRFIDTag(old.TagUID, moved.TagUID)
}

// DeleteRFIDBinding removes a binding by id. Deleting a binding that does
// not exist is not an error (idempotent, matching DeleteSpotifyContentItem).
func (s *Store) DeleteRFIDBinding(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var uid string
	if err := tx.QueryRow(`SELECT tag_uid FROM `+rfidAll+` WHERE id=?`, id).Scan(&uid); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rfid_images WHERE tag_uid=(SELECT tag_uid FROM `+rfidAll+` WHERE id=?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rfid_oled_images WHERE tag_uid=(SELECT tag_uid FROM `+rfidAll+` WHERE id=?)`, id); err != nil {
		return err
	}
	// Both tables: a card must not come back as what it was before.
	for _, table := range []string{"rfid_bindings", "rfid_bindings_extra"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE id=?`, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.followRFIDTag(uid, "")
}

func scanRFIDBinding(row interface {
	Scan(dest ...any) error
}) (RFIDBinding, error) {
	var b RFIDBinding
	var readerID sql.NullString
	var created, updated string
	if err := row.Scan(&b.ID, &readerID, &b.TagUID, &b.TargetType, &b.TargetID, &created, &updated); err != nil {
		return RFIDBinding{}, err
	}
	b.ReaderID = readerID.String
	b.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return b, nil
}

// GetRFIDBindingByID looks up one binding by id (used right after
// Create/Update to return the canonical stored row, and by the admin
// bindings-list UI).
func (s *Store) GetRFIDBindingByID(id string) (RFIDBinding, error) {
	return scanRFIDBinding(s.db.QueryRow(`SELECT `+rfidColumns+` FROM `+rfidAll+` WHERE id=?`, id))
}

// GetRFIDBindingByTagUID is the scan-time lookup: a reader reports a
// (debounced) TagUID, and this resolves it to a target, or found=false for
// an unrecognized tag (which must never trigger playback -- see docs
// "unbekannter Tag -> keine Wiedergabe").
func (s *Store) GetRFIDBindingByTagUID(tagUID string) (binding RFIDBinding, found bool, err error) {
	normalized, ok := normalizeTagUID(tagUID)
	if !ok {
		return RFIDBinding{}, false, nil
	}
	binding, err = scanRFIDBinding(s.db.QueryRow(`SELECT `+rfidColumns+` FROM `+rfidAll+` WHERE tag_uid=?`, normalized))
	if errors.Is(err, sql.ErrNoRows) {
		return RFIDBinding{}, false, nil
	}
	if err != nil {
		return RFIDBinding{}, false, err
	}
	return binding, true, nil
}

// ListRFIDBindings returns every binding, newest first, for the admin
// portal's RFID bindings list.
func (s *Store) ListRFIDBindings() ([]RFIDBinding, error) {
	rows, err := s.db.Query(`SELECT ` + rfidColumns + ` FROM ` + rfidAll + ` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RFIDBinding{}
	for rows.Next() {
		b, err := scanRFIDBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
