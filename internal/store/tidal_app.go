package store

const tidalAppConsentKey = "tidal_app.consent"

// TIDALAppConsent is what parents agreed to before the unofficial TIDAL
// service was installed, "" without an agreement.
func (s *Store) TIDALAppConsent() (string, error) {
	v, _, err := s.loadSecretSetting(tidalAppConsentKey)
	return v, err
}

func (s *Store) SaveTIDALAppConsent(v string) error {
	return s.saveSecretSetting(tidalAppConsentKey, v)
}
