package store

const oledSettingKey = "display.oled"

// OLEDSettings describe the small status display on I2C. Off by default.
type OLEDSettings struct {
	Enabled    bool   `json:"enabled"`
	Controller string `json:"controller"` // ssd1306, sh1106 or ssd1309
	Height     int    `json:"height"`     // 64 or 32
	Address    int    `json:"address"`    // 0x3C or 0x3D
	Rotate     bool   `json:"rotate"`
	Contrast   int    `json:"contrast"` // 1..255
	NightDim   bool   `json:"night_dim"`
	// NightContrast applies in the evening, never brighter than Contrast.
	NightContrast int    `json:"night_contrast"`
	Mode          string `json:"mode"` // full, mix, lite
	Idle          string `json:"idle"` // clock, card, picture
	VolumeOverlay bool   `json:"volume_overlay"`
	PlayOverlay   bool   `json:"play_overlay"`
	SleepMinutes  int    `json:"sleep_minutes"` // 0: never
	Countdown     bool   `json:"countdown"`
	Scroll        string `json:"scroll"`    // loop, once, off
	Broadcast     string `json:"broadcast"` // radio and podcasts: picture, clock
}

// DefaultOLEDSettings are what a box starts with.
func DefaultOLEDSettings() OLEDSettings {
	return OLEDSettings{Controller: "ssd1306", Height: 64, Address: 0x3C, Contrast: 127, NightContrast: 20,
		Mode: "full", Idle: "clock", VolumeOverlay: true, PlayOverlay: true, SleepMinutes: 5, Scroll: "loop", Broadcast: "picture"}
}

// Normalize replaces anything unknown by the default.
func (v OLEDSettings) Normalize() OLEDSettings {
	d := DefaultOLEDSettings()
	oneOf := func(value, fallback string, allowed ...string) string {
		for _, a := range allowed {
			if value == a {
				return value
			}
		}
		return fallback
	}
	v.Controller = oneOf(v.Controller, d.Controller, "ssd1306", "sh1106", "ssd1309")
	v.Mode = oneOf(v.Mode, d.Mode, "full", "mix", "lite")
	v.Idle = oneOf(v.Idle, d.Idle, "clock", "card", "picture")
	v.Scroll = oneOf(v.Scroll, d.Scroll, "loop", "once", "off")
	v.Broadcast = oneOf(v.Broadcast, d.Broadcast, "picture", "clock")
	if v.Height != 32 {
		v.Height = 64
	}
	if v.Address != 0x3D {
		v.Address = 0x3C
	}
	if v.Contrast < 1 || v.Contrast > 255 {
		v.Contrast = d.Contrast
	}
	if v.NightContrast < 1 || v.NightContrast > 255 {
		v.NightContrast = d.NightContrast
	}
	switch v.SleepMinutes {
	case 0, 1, 5, 15, 60:
	default:
		v.SleepMinutes = d.SleepMinutes
	}
	return v
}

// OLED reads the settings of the small display.
func (s *Store) OLED() (OLEDSettings, error) {
	v := DefaultOLEDSettings()
	if err := s.loadJSONSetting(oledSettingKey, &v); err != nil {
		return DefaultOLEDSettings(), err
	}
	return v.Normalize(), nil
}

// SaveOLED stores them.
func (s *Store) SaveOLED(v OLEDSettings) error {
	return s.saveStructSetting(oledSettingKey, v.Normalize())
}
