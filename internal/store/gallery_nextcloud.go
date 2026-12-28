package store

import (
	"encoding/json"
	"strings"
)

// GalleryNextcloud is the Nextcloud whose photo albums the box shows. The app
// password is stored separately and never returned.
type GalleryNextcloud struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Account string `json:"account"`
	// UserID names the account in Nextcloud's paths; it can differ from the
	// name used to sign in.
	UserID string `json:"user_id"`
	// CertSHA256 is the confirmed certificate of a server that has its own.
	CertSHA256 string   `json:"cert_sha256,omitempty"`
	Albums     []string `json:"albums"`
}

const (
	galleryNextcloudKey         = "gallery.nextcloud.config"
	galleryNextcloudPasswordKey = "gallery.nextcloud.password"
)

func (s *Store) LoadGalleryNextcloud() (GalleryNextcloud, error) {
	out := GalleryNextcloud{Albums: []string{}}
	raw, ok, err := s.loadSecretSetting(galleryNextcloudKey)
	if err != nil || !ok || raw == "" {
		return out, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func (s *Store) SaveGalleryNextcloud(v GalleryNextcloud) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.saveSecretSetting(galleryNextcloudKey, string(raw))
}

func (s *Store) LoadGalleryNextcloudPassword() (string, error) {
	v, _, err := s.loadSecretSetting(galleryNextcloudPasswordKey)
	return v, err
}

func (s *Store) SaveGalleryNextcloudPassword(v string) error {
	return s.saveSecretSetting(galleryNextcloudPasswordKey, strings.TrimSpace(v))
}
