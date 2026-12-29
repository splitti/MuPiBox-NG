package store

import (
	"database/sql"
	"errors"
)

// The small picture of a card for the OLED display: 128x50 dots, in a table of
// its own that older versions do not look at.
const rfidOLEDSchema = `CREATE TABLE IF NOT EXISTS rfid_oled_images(
     tag_uid TEXT PRIMARY KEY,
     data BLOB NOT NULL
   )`

// RFIDOLEDBytes is the size of the packed picture.
const RFIDOLEDBytes = 128 / 8 * 50

// SetRFIDOLEDImage stores the display picture of the card of a binding.
func (s *Store) SetRFIDOLEDImage(bindingID string, data []byte) error {
	if len(data) != RFIDOLEDBytes {
		return errors.New("wrong size of the display picture")
	}
	b, err := s.GetRFIDBindingByID(bindingID)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO rfid_oled_images(tag_uid,data) VALUES(?,?)
		ON CONFLICT(tag_uid) DO UPDATE SET data=excluded.data`, b.TagUID, data)
	return err
}

// RFIDOLEDImage returns the display picture of a card, nil without one.
func (s *Store) RFIDOLEDImage(tagUID string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRow(`SELECT data FROM rfid_oled_images WHERE tag_uid=?`, tagUID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

func (s *Store) DeleteRFIDOLEDImage(bindingID string) error {
	_, err := s.db.Exec(`DELETE FROM rfid_oled_images WHERE tag_uid=(SELECT tag_uid FROM `+rfidAll+` WHERE id=?)`, bindingID)
	return err
}

// RFIDOLEDImageTags names the cards that have a display picture.
func (s *Store) RFIDOLEDImageTags() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT tag_uid FROM rfid_oled_images`)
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
