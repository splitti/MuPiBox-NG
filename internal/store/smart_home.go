package store

// Integration credentials are separate from the public BoxSettings response.
func (s *Store) LoadSmartHomeMQTT() (string, bool, error) {
	return s.loadSecretSetting("smart_home.mqtt")
}
func (s *Store) SaveSmartHomeMQTT(value string) error {
	return s.saveSecretSetting("smart_home.mqtt", value)
}

func (s *Store) LoadSmartHomeTelegram() (string, bool, error) {
	return s.loadSecretSetting("smart_home.telegram")
}
func (s *Store) SaveSmartHomeTelegram(value string) error {
	return s.saveSecretSetting("smart_home.telegram", value)
}
func (s *Store) LoadTelegramWeeklyReport() (string, bool, error) {
	return s.loadSecretSetting("smart_home.telegram_weekly")
}
func (s *Store) SaveTelegramWeeklyReport(day string) error {
	return s.saveSecretSetting("smart_home.telegram_weekly", day)
}

func (s *Store) LoadSmartListeningReport() (string, bool, error) {
	return s.loadSecretSetting("smart_home.listening_report")
}
func (s *Store) SaveSmartListeningReport(value string) error {
	return s.saveSecretSetting("smart_home.listening_report", value)
}

func (s *Store) LoadTelegramPowerEvent() (string, bool, error) {
	return s.loadSecretSetting("smart_home.telegram_power_event")
}
func (s *Store) SaveTelegramPowerEvent(value string) error {
	return s.saveSecretSetting("smart_home.telegram_power_event", value)
}
