package store

// The second and third card reader. The first one stays in
// BoxSettings.RFID, where every version finds it.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const rfidExtraReadersKey = "rfid.extra-readers"

// MaxRFIDReaders counts the first reader too.
const MaxRFIDReaders = 3

// RFIDExtraReader is the reader at place 2 or 3.
type RFIDExtraReader struct {
	Slot       int                `json:"slot"`
	Type       string             `json:"type"`
	DevicePath string             `json:"device_path"`
	Name       string             `json:"name,omitempty"`
	Identity   RFIDReaderIdentity `json:"identity,omitempty"`
	// BusyPin and ResetPin: see RFIDSettings.
	BusyPin  int `json:"busy_pin,omitempty"`
	ResetPin int `json:"reset_pin,omitempty"`
}

type rfidExtraReaders struct {
	Readers []RFIDExtraReader `json:"readers"`
}

func (r RFIDExtraReader) validate() error {
	if r.Slot < 2 || r.Slot > MaxRFIDReaders {
		return fmt.Errorf("reader place must be 2..%d", MaxRFIDReaders)
	}
	if r.Type == "" || r.DevicePath == "" || len(r.Type) > 40 || len(r.DevicePath) > 300 || len(r.Name) > 300 {
		return errors.New("invalid card reader")
	}
	if strings.ContainsAny(r.DevicePath, "\r\n\x00") {
		return errors.New("invalid card reader path")
	}
	for _, pin := range []int{r.BusyPin, r.ResetPin} {
		if pin != 0 && (pin < 2 || pin > 27 || pin >= 7 && pin <= 11) {
			return errors.New("BUSY and RST must be free BCM header GPIOs, not the SPI pins 7..11")
		}
	}
	return nil
}

// LoadRFIDExtraReaders returns the readers 2 and 3 in this order; either may
// be missing.
func (s *Store) LoadRFIDExtraReaders() ([]RFIDExtraReader, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, rfidExtraReadersKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v rfidExtraReaders
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	var out []RFIDExtraReader
	for slot := 2; slot <= MaxRFIDReaders; slot++ {
		for _, r := range v.Readers {
			if r.Slot == slot && r.validate() == nil {
				out = append(out, r)
				break
			}
		}
	}
	return out, nil
}

// SaveRFIDExtraReader sets the reader of its place.
func (s *Store) SaveRFIDExtraReader(r RFIDExtraReader) error {
	if err := r.validate(); err != nil {
		return err
	}
	readers, err := s.LoadRFIDExtraReaders()
	if err != nil {
		return err
	}
	if slices.Contains(readers, r) {
		return nil
	}
	readers = slices.DeleteFunc(readers, func(o RFIDExtraReader) bool { return o.Slot == r.Slot })
	return s.saveStructSetting(rfidExtraReadersKey, rfidExtraReaders{Readers: append(readers, r)})
}

func (s *Store) DeleteRFIDExtraReader(slot int) error {
	readers, err := s.LoadRFIDExtraReaders()
	if err != nil {
		return err
	}
	readers = slices.DeleteFunc(readers, func(o RFIDExtraReader) bool { return o.Slot == slot })
	return s.saveStructSetting(rfidExtraReadersKey, rfidExtraReaders{Readers: append([]RFIDExtraReader{}, readers...)})
}
