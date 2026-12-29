package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// childLibrariesKey holds what a child has of its own beyond the profile
// record. Releases up to 1.2.0 never read it: for them the lists in the
// profile stay in force, so a way back shows less, never more.
const childLibrariesKey = "parental.child-libraries"

const (
	ChildBinDays       = 30
	maxChildEntries    = 2000
	maxPrivateEntries  = 8000
	MaxProfileRows     = 500
	maxChildPodcasts   = 500
	maxSubscriptionKey = 200
)

// ProfileColors are the colours of the dot on the display, one per child.
var ProfileColors = []string{"#FFFFFF", "#FF0000", "#00FF00", "#0000FF", "#FFFF00", "#FF00FF", "#00FFFF", "#FF7F00", "#808080"}

// ChildLibrary is what a profile adds to its lists of rows and Spotify items.
type ChildLibrary struct {
	// Own: the child has a library of its own. Its lists decide what is
	// shown, and cards for something else do not play.
	Own   bool   `json:"own,omitempty"`
	Color string `json:"color,omitempty"`
	// Subscriptions are Smart Sync sources ("artist:ID"); what they deliver
	// belongs to the child. Hidden are "type:ID" entries the child does not see.
	Subscriptions []string `json:"subscriptions,omitempty"`
	Hidden        []string `json:"hidden,omitempty"`
	// Podcasts keeps the number of offline episodes per media row.
	Podcasts map[string]string `json:"podcasts,omitempty"`
}

// BinnedChild is a removed child. Progress and history stay in place.
type BinnedChild struct {
	Profile ParentalProfile `json:"profile"`
	Library ChildLibrary    `json:"library"`
	Removed string          `json:"removed"`
}

type ChildLibraries struct {
	Children map[string]ChildLibrary `json:"children,omitempty"`
	Bin      map[string]BinnedChild  `json:"bin,omitempty"`
	// Private lists rows, Spotify items and subscriptions added for single
	// children. Children without a library of their own do not see them.
	Private []string `json:"private,omitempty"`
}

func (l ChildLibrary) Clone() ChildLibrary {
	l.Subscriptions = slices.Clone(l.Subscriptions)
	l.Hidden = slices.Clone(l.Hidden)
	podcasts := make(map[string]string, len(l.Podcasts))
	for k, v := range l.Podcasts {
		podcasts[k] = v
	}
	l.Podcasts = podcasts
	return l
}

func (v ChildLibraries) Clone() ChildLibraries {
	out := ChildLibraries{Children: map[string]ChildLibrary{}, Bin: map[string]BinnedChild{}, Private: slices.Clone(v.Private)}
	for id, l := range v.Children {
		out.Children[id] = l.Clone()
	}
	for id, b := range v.Bin {
		b.Profile, b.Library = CloneParentalProfile(b.Profile), b.Library.Clone()
		out.Bin[id] = b
	}
	return out
}

func validLibraryKey(key string) bool {
	return key != "" && len(key) <= maxSubscriptionKey && !strings.ContainsAny(key, "\x00\r\n\t ")
}

func validLibraryKeys(keys []string, limit int) bool {
	if len(keys) > limit {
		return false
	}
	seen := map[string]bool{}
	for _, key := range keys {
		if !validLibraryKey(key) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func ValidPodcastOfflineMode(mode string) bool {
	return slices.Contains([]string{"off", "1", "3", "5", "10", "all"}, mode)
}

func (l ChildLibrary) Validate() error {
	if l.Color != "" && !slices.Contains(ProfileColors, l.Color) {
		return errors.New("invalid profile colour")
	}
	if !validLibraryKeys(l.Subscriptions, maxChildEntries) || !validLibraryKeys(l.Hidden, maxChildEntries) || len(l.Podcasts) > maxChildPodcasts {
		return errors.New("invalid library of a child")
	}
	for row, mode := range l.Podcasts {
		if !validLibraryKey(row) || !ValidPodcastOfflineMode(mode) {
			return errors.New("invalid podcast setting of a child")
		}
	}
	return nil
}

func (v ChildLibraries) Validate() error {
	for id, l := range v.Children {
		if !ValidParentalProfileID(id) {
			return errors.New("invalid profile")
		}
		if err := l.Validate(); err != nil {
			return err
		}
	}
	for id, b := range v.Bin {
		if !ValidParentalProfileID(id) {
			return errors.New("invalid profile")
		}
		if err := b.Library.Validate(); err != nil {
			return err
		}
	}
	if !validLibraryKeys(v.Private, maxPrivateEntries) {
		return errors.New("too many entries for single children")
	}
	return nil
}

func (s *Store) LoadChildLibraries() (ChildLibraries, error) {
	raw, ok, err := s.loadSecretSetting(childLibrariesKey)
	var v ChildLibraries
	if err == nil && ok {
		err = json.Unmarshal([]byte(raw), &v)
	}
	return v.Clone(), err
}

func saveChildLibrariesTx(tx *sql.Tx, v ChildLibraries) error {
	if err := v.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at", childLibrariesKey, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// SaveProfilesAndLibraries writes both records or neither. The purged
// profiles lose their progress, history and favourites as well.
func (s *Store) SaveProfilesAndLibraries(r ParentalRuntimeState, v ChildLibraries, purged ...string) error {
	for _, id := range purged {
		if _, used := r.Profiles[id]; used || !ValidParentalProfileID(id) {
			return errors.New("this profile is in use")
		}
	}
	return s.saveStructSettingWith(parentalRuntimeSettingKey, NormalizeParentalRuntime(r), func(tx *sql.Tx) error {
		for _, id := range purged {
			if err := deleteProfileDataTx(tx, id); err != nil {
				return err
			}
		}
		return saveChildLibrariesTx(tx, v)
	})
}

// PodcastInUse tells whether anybody on the box has started this episode and
// not finished it.
func (s *Store) PodcastInUse(mediaID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM playback_progress WHERE provider='podcast' AND media_id=? AND position_ms>0 AND completed=0`, mediaID).Scan(&n)
	return n > 0, err
}

// SpotifySyncOwned lists the entries Smart Sync added itself.
func (s *Store) SpotifySyncOwned() (map[string]bool, error) {
	out := map[string]bool{}
	raw, ok, err := s.loadSecretSetting(smartSyncManifestKey)
	if err != nil || !ok {
		return out, err
	}
	var m syncManifest
	if err = json.Unmarshal([]byte(raw), &m); err != nil {
		return out, err
	}
	for id := range m.Owned {
		out[id] = true
	}
	return out, nil
}
