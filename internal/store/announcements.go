package store

import (
	"fmt"
	"slices"
	"strings"
)

// Spoken notes of the box when a card cannot do what was expected. All are
// off until a parent switches them on.

var AnnouncementKeys = []string{"unknown_card", "no_router", "no_internet", "weak_wifi", "slow", "nas", "spotify", "battery"}

const (
	announcementsSetting  = "announcements"
	maxAnnouncementLength = 300
)

// Announcement is one note; an empty text speaks the standard sentence.
type Announcement struct {
	Enabled bool   `json:"enabled"`
	Text    string `json:"text,omitempty"`
}

func (s *Store) Announcements() (map[string]Announcement, error) {
	out := map[string]Announcement{}
	err := s.loadJSONSetting(announcementsSetting, &out)
	return out, err
}

func (s *Store) SaveAnnouncements(list map[string]Announcement) error {
	clean := map[string]Announcement{}
	for key, a := range list {
		if !slices.Contains(AnnouncementKeys, key) {
			return fmt.Errorf("unknown announcement %q", key)
		}
		a.Text = strings.TrimSpace(a.Text)
		if len([]rune(a.Text)) > maxAnnouncementLength {
			return fmt.Errorf("an announcement has at most %d characters", maxAnnouncementLength)
		}
		clean[key] = a
	}
	return s.saveStructSetting(announcementsSetting, clean)
}
