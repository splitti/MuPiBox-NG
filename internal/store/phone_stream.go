package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// The phone stream: phones that may play to the box over Bluetooth.

const (
	phoneStreamKey = "phone.stream"
	// MaxPhones bounds the list; BlueZ keeps the keys of each of them.
	MaxPhones          = 10
	defaultPairMinutes = 2
)

// PhonePairMinutes are the times the box may stay visible.
var PhonePairMinutes = []int{1, 2, 5}

type PhoneDevice struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

type PhoneStreamSettings struct {
	Enabled     bool          `json:"enabled"`
	PairMinutes int           `json:"pair_minutes"`
	Phones      []PhoneDevice `json:"phones"`
}

func (v PhoneStreamSettings) validate() error {
	if !slices.Contains(PhonePairMinutes, v.PairMinutes) {
		return errors.New("unknown pairing time")
	}
	if len(v.Phones) > MaxPhones {
		return errors.New("too many phones: remove one first")
	}
	for _, p := range v.Phones {
		if len(p.Address) != 17 || strings.Trim(p.Address, "0123456789ABCDEF:") != "" || len(p.Name) > 1000 {
			return errors.New("invalid phone")
		}
	}
	return nil
}

func (s *Store) LoadPhoneStream() (PhoneStreamSettings, error) {
	v := PhoneStreamSettings{PairMinutes: defaultPairMinutes, Phones: []PhoneDevice{}}
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, phoneStreamKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return v, err
	}
	if v.Phones == nil {
		v.Phones = []PhoneDevice{}
	}
	return v, v.validate()
}

// ChangePhoneStream changes the settings; two changes at once never lose one.
func (s *Store) ChangePhoneStream(change func(*PhoneStreamSettings)) (PhoneStreamSettings, error) {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	v, err := s.LoadPhoneStream()
	if err != nil {
		return v, err
	}
	change(&v)
	return v, s.savePhoneStream(v)
}

// AddPhone stores a phone that was paired, or its new name.
func (s *Store) AddPhone(p PhoneDevice) error {
	_, err := s.ChangePhoneStream(func(v *PhoneStreamSettings) {
		v.Phones = slices.DeleteFunc(v.Phones, func(old PhoneDevice) bool { return old.Address == p.Address })
		v.Phones = append(v.Phones, p)
	})
	return err
}

func (s *Store) savePhoneStream(v PhoneStreamSettings) error {
	if v.Phones == nil {
		v.Phones = []PhoneDevice{}
	}
	if err := v.validate(); err != nil {
		return err
	}
	return s.saveStructSetting(phoneStreamKey, v)
}
