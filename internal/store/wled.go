package store

import (
	"encoding/json"

	"mupibox/internal/wled"
)

const wledKey = "wled.config"

type WLEDDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// Child allows apps with the wled permission to control the device.
	Child  bool                   `json:"child"`
	Events map[string]wled.Action `json:"events,omitempty"`
}

type WLEDConfig struct {
	Devices []WLEDDevice `json:"devices"`
}

func (s *Store) LoadWLED() (WLEDConfig, error) {
	c := WLEDConfig{Devices: []WLEDDevice{}}
	raw, ok, e := s.loadSecretSetting(wledKey)
	if e != nil || !ok {
		return c, e
	}
	e = json.Unmarshal([]byte(raw), &c)
	return c, e
}

func (s *Store) SaveWLED(c WLEDConfig) error { return s.saveStructSetting(wledKey, c) }
