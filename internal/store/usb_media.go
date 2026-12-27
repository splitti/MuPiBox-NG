package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"
)

// USBMediaSettings decide what happens with USB storage. The zero value is
// the default: playable at once, shown the way the interface suggests.
type USBMediaSettings struct {
	Disabled        bool   `json:"disabled"`
	RequireApproval bool   `json:"require_approval"`
	OnPlug          string `json:"on_plug"` // "" by interface, or row, symbol, play
	// RestrictedProfiles also offers USB media to child profiles that only
	// see the media assigned to them.
	RestrictedProfiles bool             `json:"restricted_profiles"`
	Known              []USBKnownMedium `json:"known,omitempty"`
}

type USBKnownMedium struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Approved bool      `json:"approved"`
	SeenAt   time.Time `json:"seen_at"`
}

const usbMediaSettingKey = "usb_media"
const maxKnownUSBMedia = 32

var usbMediumIDPattern = regexp.MustCompile(`^usb-[0-9a-f]{16}$`)

func ValidUSBMediumID(id string) bool { return usbMediumIDPattern.MatchString(id) }

func (s USBMediaSettings) Approved(id string) bool {
	return slices.ContainsFunc(s.Known, func(m USBKnownMedium) bool { return m.ID == id && m.Approved })
}

func (s *Store) LoadUSBMediaSettings() (USBMediaSettings, error) {
	var raw string
	var out USBMediaSettings
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, usbMediaSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &out)
	}
	return out, err
}

func (s *Store) SaveUSBMediaSettings(value USBMediaSettings) error {
	if !slices.Contains([]string{"", "row", "symbol", "play"}, value.OnPlug) {
		return errors.New("invalid USB behaviour")
	}
	for _, medium := range value.Known {
		if !ValidUSBMediumID(medium.ID) {
			return errors.New("invalid USB medium")
		}
	}
	return s.saveStructSetting(usbMediaSettingKey, value)
}

// NoteUSBMedium remembers a medium and returns the IDs that fell off the
// list: the oldest ones without approval go first.
func (v *USBMediaSettings) NoteUSBMedium(id, label string, now time.Time) []string {
	approved := v.Approved(id)
	v.Known = slices.DeleteFunc(v.Known, func(m USBKnownMedium) bool { return m.ID == id })
	v.Known = append(v.Known, USBKnownMedium{ID: id, Label: label, Approved: approved, SeenAt: now.UTC()})
	var dropped []string
	for len(v.Known) > maxKnownUSBMedia {
		drop := slices.IndexFunc(v.Known[:len(v.Known)-1], func(m USBKnownMedium) bool { return !m.Approved })
		drop = max(drop, 0)
		dropped = append(dropped, v.Known[drop].ID)
		v.Known = slices.Delete(v.Known, drop, drop+1)
	}
	return dropped
}
