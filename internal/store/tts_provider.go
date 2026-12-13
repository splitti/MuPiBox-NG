package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func validTTSOnlineProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "azure", "google-cloud":
		return true
	default:
		return false
	}
}

func validTTSProviderSecret(provider, name string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	name = strings.ToLower(strings.TrimSpace(name))
	switch provider + "/" + name {
	case "azure/api_key", "google-cloud/service_account":
		return true
	default:
		return false
	}
}

func (s *Store) loadTTSProviderSecret(provider, name string) (string, bool, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	name = strings.ToLower(strings.TrimSpace(name))
	if !validTTSProviderSecret(provider, name) {
		return "", false, fmt.Errorf("unsupported TTS provider secret %q/%q", provider, name)
	}
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, "tts."+provider+"."+name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, strings.TrimSpace(value) != "", nil
}

func (s *Store) saveTTSProviderSecret(provider, name, value string) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	name = strings.ToLower(strings.TrimSpace(name))
	if !validTTSProviderSecret(provider, name) {
		return fmt.Errorf("unsupported TTS provider secret %q/%q", provider, name)
	}
	key := "tts." + provider + "." + name
	value = strings.TrimSpace(value)
	if value == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, value, now)
	return err
}

// LoadTTSProviderAPIKey returns an online TTS provider credential without ever
// embedding it in BoxSettings or API responses.
func (s *Store) LoadTTSProviderAPIKey(provider string) (string, bool, error) {
	if strings.ToLower(strings.TrimSpace(provider)) != "azure" {
		return "", false, fmt.Errorf("unsupported TTS API-key provider %q", provider)
	}
	return s.loadTTSProviderSecret("azure", "api_key")
}

// SaveTTSProviderAPIKey stores provider credentials in the settings table,
// separate from the user-visible BoxSettings JSON. Empty removes the secret.
func (s *Store) SaveTTSProviderAPIKey(provider, value string) error {
	if strings.ToLower(strings.TrimSpace(provider)) != "azure" {
		return fmt.Errorf("unsupported TTS API-key provider %q", provider)
	}
	return s.saveTTSProviderSecret("azure", "api_key", value)
}

func (s *Store) LoadTTSProviderServiceAccount(provider string) (string, bool, error) {
	if strings.ToLower(strings.TrimSpace(provider)) != "google-cloud" {
		return "", false, fmt.Errorf("unsupported TTS service-account provider %q", provider)
	}
	return s.loadTTSProviderSecret("google-cloud", "service_account")
}

func (s *Store) SaveTTSProviderServiceAccount(provider, value string) error {
	if strings.ToLower(strings.TrimSpace(provider)) != "google-cloud" {
		return fmt.Errorf("unsupported TTS service-account provider %q", provider)
	}
	return s.saveTTSProviderSecret("google-cloud", "service_account", value)
}
