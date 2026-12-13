package store

import (
	"fmt"
	"strings"
	"time"
)

// UpdateAdminLanguage changes only the administrator UI language in the
// persisted JSON. Unlike SaveBoxSettings, this endpoint must not validate or
// rewrite unrelated box settings: older installations may still contain
// settings that a newer release no longer accepts (e.g. screensaver styles).
// json_set keeps all other JSON keys, including unknown/future keys, intact.
func (s *Store) UpdateAdminLanguage(language string) (bool, error) {
	language = strings.ToLower(strings.TrimSpace(language))
	if !ValidAdminLanguages[language] {
		return false, fmt.Errorf("admin_language must be one of en, de, fr, es, it, nl or sv")
	}
	s.invalidateBoxSettingsCache()
	defer s.invalidateBoxSettingsCache()
	result, err := s.db.Exec(`UPDATE settings
SET value=json_set(value, '$.admin_language', ?, '$.admin_language_auto_detect', json('false')),
    updated_at=?
WHERE key='box.settings'`, language, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}
