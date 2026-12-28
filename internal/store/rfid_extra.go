package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Cards for targets that came after schema 29. rfid_bindings names its
// target types in a CHECK. Widening it would mean a new schema number, which
// older versions refuse to open, and a backup with such a card would not
// restore there. A second table keeps the way back open. Callers see one list.
const rfidExtraSchema = `CREATE TABLE IF NOT EXISTS rfid_bindings_extra(
     id TEXT PRIMARY KEY,
     reader_id TEXT,
     tag_uid TEXT NOT NULL UNIQUE,
     target_type TEXT NOT NULL,
     target_id TEXT NOT NULL,
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL
   )`

const rfidColumns = `id,reader_id,tag_uid,target_type,target_id,created_at,updated_at`

// An older version knows only rfid_bindings and may have bound the same card
// again. That is the later decision, so it hides the extra row.
const rfidAll = `(SELECT ` + rfidColumns + ` FROM rfid_bindings UNION ALL
  SELECT ` + rfidColumns + ` FROM rfid_bindings_extra WHERE tag_uid NOT IN (SELECT tag_uid FROM rfid_bindings))`

func rfidTable(targetType string) string {
	if targetType == "audiobookshelf-book" || targetType == "jellyfin-item" || targetType == "local-artist" {
		return "rfid_bindings_extra"
	}
	return "rfid_bindings"
}

// rfidTagFree reports ErrRFIDTagAlreadyBound if another binding than exceptID
// has the card, whichever table it is in.
func rfidTagFree(tx *sql.Tx, tagUID, exceptID string) error {
	var id string
	err := tx.QueryRow(`SELECT id FROM `+rfidAll+` WHERE tag_uid=? AND id<>?`, tagUID, exceptID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("tag %q is %w", tagUID, ErrRFIDTagAlreadyBound)
}

// moveRFIDBindingTx gives a binding another target and, unless tagUID is
// empty, another card. It returns the new id, or sql.ErrNoRows.
func moveRFIDBindingTx(tx *sql.Tx, id, tagUID, targetType, targetID string) (string, error) {
	old, err := scanRFIDBinding(tx.QueryRow(`SELECT `+rfidColumns+` FROM `+rfidAll+` WHERE id=?`, id))
	if err != nil {
		return "", err
	}
	newID := "rfid-" + tagUID
	if tagUID == "" {
		newID, tagUID = id, old.TagUID
	}
	if err := rfidTagFree(tx, tagUID, id); err != nil {
		return "", err
	}
	if tagUID != old.TagUID || targetType != old.TargetType || targetID != old.TargetID {
		if _, err := tx.Exec(`DELETE FROM rfid_images WHERE tag_uid IN (?,?)`, old.TagUID, tagUID); err != nil {
			return "", err
		}
		if _, err := tx.Exec(`DELETE FROM rfid_oled_images WHERE tag_uid IN (?,?)`, old.TagUID, tagUID); err != nil {
			return "", err
		}
	}
	from, to := rfidTable(old.TargetType), rfidTable(targetType)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// A hidden row of the old card must not surface once the card is free.
	if from == "rfid_bindings" {
		if _, err := tx.Exec(`DELETE FROM rfid_bindings_extra WHERE id=?`, id); err != nil {
			return "", err
		}
	}
	if from == to {
		_, err = tx.Exec(`UPDATE `+to+` SET id=?,tag_uid=?,target_type=?,target_id=?,updated_at=? WHERE id=?`,
			newID, tagUID, targetType, targetID, now, id)
		return newID, err
	}
	if _, err := tx.Exec(`DELETE FROM `+from+` WHERE id=?`, id); err != nil {
		return "", err
	}
	_, err = tx.Exec(`INSERT INTO `+to+`(`+rfidColumns+`) VALUES(?,?,?,?,?,?,?)`,
		newID, nullableString(old.ReaderID), tagUID, targetType, targetID, old.CreatedAt.Format(time.RFC3339Nano), now)
	return newID, err
}
