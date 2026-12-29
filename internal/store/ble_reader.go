package store

// The wireless card reader has a setting of its own: the box settings only
// know wired reader types, and older versions must keep loading them.

const bleReaderSetting = "rfid.ble"

// BLEReaderSettings switches the wireless reader on. Key is the shared text of
// its firmware; it is never handed out again.
type BLEReaderSettings struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
}

// BLEReader returns the settings, off and without key if none were saved.
func (s *Store) BLEReader() (BLEReaderSettings, error) {
	var v BLEReaderSettings
	err := s.loadJSONSetting(bleReaderSetting, &v)
	return v, err
}

// SaveBLEReader stores the settings.
func (s *Store) SaveBLEReader(v BLEReaderSettings) error {
	return s.saveStructSetting(bleReaderSetting, v)
}
