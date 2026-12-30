package store

import "time"

// WiFiWatchdog restarts the box when its Wi-Fi chip has stopped answering
// (NG#156). It has its own settings key, so older versions ignore it.
type WiFiWatchdog struct {
	Restart bool `json:"restart"`
	// Restarts of the last day, to never end in a restart loop.
	Restarts []time.Time `json:"restarts,omitempty"`
}

const wifiWatchdogSetting = "wifi.watchdog"

func (s *Store) WiFiWatchdog() (WiFiWatchdog, error) {
	var out WiFiWatchdog
	err := s.loadJSONSetting(wifiWatchdogSetting, &out)
	return out, err
}

func (s *Store) SaveWiFiWatchdog(v WiFiWatchdog) error {
	return s.saveStructSetting(wifiWatchdogSetting, v)
}
