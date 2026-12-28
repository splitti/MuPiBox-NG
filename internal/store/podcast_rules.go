package store

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// PodcastSelection says which episodes of a feed the box offers. Episodes
// count from the newest one, which is number 0.
type PodcastSelection struct {
	Mode  string `json:"mode"` // "" or "all", "newest", "oldest", "range"
	Count int    `json:"count,omitempty"`
	From  int    `json:"from,omitempty"`
	To    int    `json:"to,omitempty"`
}

const (
	podcastSelectionSetting = "podcast.selection"
	maxPodcastEpisodeNumber = 10000
)

// PodcastSelections is keyed by the feed address: two tiles of one feed offer
// the same episodes.
func (s *Store) PodcastSelections() (map[string]PodcastSelection, error) {
	out := map[string]PodcastSelection{}
	err := s.loadJSONSetting(podcastSelectionSetting, &out)
	return out, err
}

func (s *Store) SetPodcastSelection(feedURL string, sel PodcastSelection) error {
	feedURL = strings.TrimSpace(feedURL)
	if feedURL == "" {
		return errors.New("feed address is required")
	}
	switch sel.Mode {
	case "", "all":
		sel = PodcastSelection{}
	case "newest", "oldest":
		if sel.Count < 1 || sel.Count > maxPodcastEpisodeNumber {
			return errors.New("the number of episodes must be 1 or more")
		}
		sel.From, sel.To = 0, 0
	case "range":
		if sel.From < 0 || sel.To < sel.From || sel.To > maxPodcastEpisodeNumber {
			return errors.New("the range needs a first and a last episode")
		}
		sel.Count = 0
	default:
		return errors.New("unknown selection")
	}
	list, err := s.PodcastSelections()
	if err != nil {
		return err
	}
	if sel.Mode == "" {
		delete(list, feedURL)
	} else {
		list[feedURL] = sel
	}
	return s.saveStructSetting(podcastSelectionSetting, list)
}

// PodcastMarks: how long an episode counts as new (0: no marker) and how long
// a position is remembered (0: always).
type PodcastMarks struct {
	NewDays    int       `json:"new_days"`
	KeepMonths int       `json:"keep_months"`
	NewSince   time.Time `json:"new_since,omitzero"`
}

const podcastMarksSetting = "podcast.marks"

func (s *Store) PodcastMarks() (PodcastMarks, error) {
	var out PodcastMarks
	err := s.loadJSONSetting(podcastMarksSetting, &out)
	return out, err
}

// SavePodcastMarks keeps the day the marker was switched on: older episodes
// are not new then.
func (s *Store) SavePodcastMarks(newDays, keepMonths int, now time.Time) (PodcastMarks, error) {
	if !slices.Contains([]int{0, 3, 7, 14}, newDays) || !slices.Contains([]int{0, 1, 3, 6, 12}, keepMonths) {
		return PodcastMarks{}, errors.New("unsupported value")
	}
	marks, err := s.PodcastMarks()
	if err != nil {
		return PodcastMarks{}, err
	}
	switch {
	case newDays == 0:
		marks.NewSince = time.Time{}
	case marks.NewDays == 0 || marks.NewSince.IsZero():
		marks.NewSince = now.UTC()
	}
	marks.NewDays, marks.KeepMonths = newDays, keepMonths
	return marks, s.saveStructSetting(podcastMarksSetting, marks)
}

const podcastSeenSetting = "podcast.seen"

// PodcastSeen is when the box first saw each feed while marking was on:
// episodes published before that are not new.
func (s *Store) PodcastSeen() (map[string]time.Time, error) {
	out := map[string]time.Time{}
	err := s.loadJSONSetting(podcastSeenSetting, &out)
	return out, err
}

func (s *Store) NotePodcastSeen(feedURL string, now time.Time) error {
	seen, err := s.PodcastSeen()
	if err != nil {
		return err
	}
	if _, ok := seen[feedURL]; ok {
		return nil
	}
	seen[feedURL] = now.UTC()
	return s.saveStructSetting(podcastSeenSetting, seen)
}
