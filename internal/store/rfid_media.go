package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// A card's own picture and the flex card. Both are keyed by the card itself,
// in tables older versions do not look at.
const rfidImageSchema = `CREATE TABLE IF NOT EXISTS rfid_images(
     tag_uid TEXT PRIMARY KEY,
     content_type TEXT NOT NULL,
     data BLOB NOT NULL
   )`

// MaxRFIDImage keeps database and backup small: the picture is a thumbnail.
const MaxRFIDImage = 256 << 10

const rfidFlexSetting = "rfid.flex_tag"

// SetRFIDImage stores the picture of the card of one binding.
func (s *Store) SetRFIDImage(bindingID, contentType string, data []byte) error {
	if contentType != "image/jpeg" && contentType != "image/png" {
		return errors.New("card picture must be PNG or JPEG")
	}
	if len(data) == 0 || len(data) > MaxRFIDImage {
		return fmt.Errorf("card picture must have at most %d KB", MaxRFIDImage>>10)
	}
	b, err := s.GetRFIDBindingByID(bindingID)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO rfid_images(tag_uid,content_type,data) VALUES(?,?,?)
		ON CONFLICT(tag_uid) DO UPDATE SET content_type=excluded.content_type,data=excluded.data`, b.TagUID, contentType, data)
	return err
}

// RFIDImage returns the picture of a binding, or sql.ErrNoRows.
func (s *Store) RFIDImage(bindingID string) (contentType string, data []byte, err error) {
	err = s.db.QueryRow(`SELECT content_type,data FROM rfid_images WHERE tag_uid=(SELECT tag_uid FROM `+rfidAll+` WHERE id=?)`, bindingID).Scan(&contentType, &data)
	return contentType, data, err
}

func (s *Store) DeleteRFIDImage(bindingID string) error {
	_, err := s.db.Exec(`DELETE FROM rfid_images WHERE tag_uid=(SELECT tag_uid FROM `+rfidAll+` WHERE id=?)`, bindingID)
	return err
}

// RFIDImageTags names the cards that have a picture.
func (s *Store) RFIDImageTags() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT tag_uid FROM rfid_images`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out[uid] = true
	}
	return out, rows.Err()
}

// RFIDFlexTag is the card whose medium can be changed without the reader.
func (s *Store) RFIDFlexTag() (string, error) {
	var uid string
	err := s.loadJSONSetting(rfidFlexSetting, &uid)
	return uid, err
}

// SetRFIDFlexTag makes the card of a binding the only flex card; "" ends it.
func (s *Store) SetRFIDFlexTag(bindingID string) error {
	uid := ""
	if bindingID != "" {
		b, err := s.GetRFIDBindingByID(bindingID)
		if err != nil {
			return err
		}
		uid = b.TagUID
	}
	return s.saveStructSetting(rfidFlexSetting, uid)
}

// RFIDImport is one line of a card table.
type RFIDImport struct{ TagUID, TargetType, TargetID string }

// ImportRFIDBindings adds cards and gives known ones their medium, all or
// nothing. Reward cards are left as they are and counted as skipped.
func (s *Store) ImportRFIDBindings(list []RFIDImport) (added, changed, skipped int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	for _, in := range list {
		uid, err := validateRFIDBindingInput(in.TagUID, in.TargetType, in.TargetID)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("card %s: %w", in.TagUID, err)
		}
		old, err := scanRFIDBinding(tx.QueryRow(`SELECT `+rfidColumns+` FROM `+rfidAll+` WHERE tag_uid=?`, uid))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			now := time.Now().UTC().Format(time.RFC3339Nano)
			if _, err := tx.Exec(`DELETE FROM rfid_images WHERE tag_uid=?`, uid); err != nil {
				return 0, 0, 0, err
			}
			if _, err := tx.Exec(`DELETE FROM rfid_oled_images WHERE tag_uid=?`, uid); err != nil {
				return 0, 0, 0, err
			}
			if _, err := tx.Exec(`INSERT INTO `+rfidTable(in.TargetType)+`(`+rfidColumns+`) VALUES(?,?,?,?,?,?,?)`,
				"rfid-"+uid, nil, uid, in.TargetType, in.TargetID, now, now); err != nil {
				return 0, 0, 0, err
			}
			added++
		case err != nil:
			return 0, 0, 0, err
		case old.TargetType == "reward-daily-time":
			skipped++
		case old.TargetType == in.TargetType && old.TargetID == in.TargetID:
			skipped++
		default:
			if _, err := moveRFIDBindingTx(tx, old.ID, "", in.TargetType, in.TargetID); err != nil {
				return 0, 0, 0, err
			}
			changed++
		}
	}
	return added, changed, skipped, tx.Commit()
}

const (
	rfidAlbumsSetting      = "rfid.albums"
	rfidAlbumWindowSetting = "rfid.album_window"
)

// RFIDAlbumChoices names per card the album it starts.
func (s *Store) RFIDAlbumChoices() map[string]string {
	out := map[string]string{}
	_ = s.loadJSONSetting(rfidAlbumsSetting, &out)
	return out
}

func (s *Store) SetRFIDAlbumChoice(tagUID, album string) error {
	choices := s.RFIDAlbumChoices()
	choices[tagUID] = album
	return s.saveStructSetting(rfidAlbumsSetting, choices)
}

// RFIDAlbumWindow: seconds after a card in which the dial picks albums;
// 0 means until another card.
func (s *Store) RFIDAlbumWindow() int {
	seconds := 20
	_ = s.loadJSONSetting(rfidAlbumWindowSetting, &seconds)
	return seconds
}

func (s *Store) SaveRFIDAlbumWindow(seconds int) error {
	if seconds < 0 || seconds > 120 {
		return errors.New("the time must be 0 to 120 seconds")
	}
	return s.saveStructSetting(rfidAlbumWindowSetting, seconds)
}

// followRFIDTag keeps the flex card and the album choice with the binding:
// they move to its new card, or end when newUID is empty.
func (s *Store) followRFIDTag(oldUID, newUID string) error {
	if oldUID == "" || oldUID == newUID {
		return nil
	}
	if flex, err := s.RFIDFlexTag(); err != nil {
		return err
	} else if flex == oldUID {
		if err := s.saveStructSetting(rfidFlexSetting, newUID); err != nil {
			return err
		}
	}
	choices := s.RFIDAlbumChoices()
	album, ok := choices[oldUID]
	if !ok {
		return nil
	}
	delete(choices, oldUID)
	if newUID != "" {
		choices[newUID] = album
	}
	return s.saveStructSetting(rfidAlbumsSetting, choices)
}
