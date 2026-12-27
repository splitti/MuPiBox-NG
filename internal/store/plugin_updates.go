package store

import "errors"

const pluginUpdateSettingKey = "community.update-job.v1"

// SaveCommunityUpdateJob keeps the last common update of the community apps.
// Older releases ignore the key.
func (s *Store) SaveCommunityUpdateJob(raw string) error {
	if len(raw) > 256<<10 {
		return errors.New("community update status too large")
	}
	return s.saveSecretSetting(pluginUpdateSettingKey, raw)
}

// LoadCommunityUpdateJob returns "" if there was none yet.
func (s *Store) LoadCommunityUpdateJob() (string, error) {
	raw, ok, err := s.loadSecretSetting(pluginUpdateSettingKey)
	if err != nil || !ok {
		return "", err
	}
	return raw, nil
}
