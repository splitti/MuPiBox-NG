package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const networkIntentKey = "network.pending_change"

// NetworkIntent is what a network change would mean for the settings. It is
// kept apart until the change is final: the box applies its settings at every
// start and would otherwise repeat a change that was taken back.
type NetworkIntent struct {
	ChangeID         string               `json:"change_id"`
	PrimaryMAC       string               `json:"primary_mac,omitempty"`
	PrimaryInterface string               `json:"primary_interface,omitempty"`
	SSID             string               `json:"ssid,omitempty"`
	Profile          *WiFiNetworkSettings `json:"profile,omitempty"` // nil: the network is forgotten
}

// Apply writes the intent into the settings.
func (n NetworkIntent) Apply(w *WiFiSettings) {
	if n.PrimaryMAC != "" {
		w.PrimaryMAC, w.PrimaryInterface = strings.ToLower(n.PrimaryMAC), n.PrimaryInterface
		w.DisableOnboard, w.DisabledInterfaces = false, nil
	}
	if n.SSID == "" {
		return
	}
	if n.Profile == nil {
		delete(w.Profiles, n.SSID)
		return
	}
	if w.Profiles == nil {
		w.Profiles = map[string]WiFiNetworkSettings{}
	}
	w.Profiles[n.SSID] = *n.Profile
}

func (s *Store) LoadNetworkIntent() (*NetworkIntent, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, networkIntentKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var n NetworkIntent
	if json.Unmarshal([]byte(raw), &n) != nil || n.ChangeID == "" {
		return nil, s.DeleteNetworkIntent()
	}
	return &n, nil
}

func (s *Store) SaveNetworkIntent(n NetworkIntent) error {
	return s.saveStructSetting(networkIntentKey, n)
}

func (s *Store) DeleteNetworkIntent() error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, networkIntentKey)
	return err
}
