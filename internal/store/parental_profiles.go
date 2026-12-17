package store

import (
	"fmt"
	"regexp"
	"strings"
)

const MaxParentalProfiles = 8

var parentalProfileID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,31}$")

// ProfileAppearance contains only UI preferences; global hardware and
// safety settings are never replaced when a child changes profiles.
type ProfileAppearance struct {
	VolumePercent *int   `json:"volume_percent,omitempty"`
	Theme         string `json:"theme,omitempty"`
	Brightness    int    `json:"brightness,omitempty"`
	ClockFormat   string `json:"clock_format,omitempty"`
}

func (v ProfileAppearance) Validate() error {
	if v.VolumePercent != nil && (*v.VolumePercent < 0 || *v.VolumePercent > 100) {
		return fmt.Errorf("invalid profile volume")
	}
	if v.Brightness < 0 || v.Brightness > 100 {
		return fmt.Errorf("invalid profile brightness")
	}
	if v.ClockFormat != "" && v.ClockFormat != "12h" && v.ClockFormat != "24h" {
		return fmt.Errorf("invalid profile clock format")
	}
	if v.Theme != "" && (len(v.Theme) > 100 || !(validID.MatchString(v.Theme) || homeAppID.MatchString(v.Theme))) {
		return fmt.Errorf("invalid profile theme")
	}
	return nil
}

type ParentalProfile struct {
	AudibleSharedProgress bool                  `json:"audible_shared_progress,omitempty"`
	Appearance            ProfileAppearance     `json:"appearance,omitempty"`
	PINHash               string                `json:"pin_hash,omitempty"`
	QuietWindows          []ParentalQuietWindow `json:"quiet_windows,omitempty"`
	Tiles                 map[string]TileBudget `json:"tiles,omitempty"`
	SpotifyRestricted     bool                  `json:"spotify_restricted,omitempty"`
	SpotifyItems          []string              `json:"spotify_items,omitempty"`
	LibraryRestricted     bool                  `json:"library_restricted,omitempty"`
	LibraryRows           []string              `json:"library_rows,omitempty"`
	Photos                PhotoBudget           `json:"photos,omitempty"`
	Name                  string                `json:"name"`
	ListeningLimits       map[string]int        `json:"listening_limits,omitempty"`
	GameLimits            map[string]int        `json:"game_limits,omitempty"`
	ListeningSeconds      map[string]int64      `json:"listening_seconds,omitempty"`
	GameSeconds           map[string]int64      `json:"game_seconds,omitempty"`
	ListeningExtensions   map[string]int        `json:"listening_extensions,omitempty"`
	GameExtensions        map[string]int        `json:"game_extensions,omitempty"`
}

func ValidParentalProfileID(id string) bool { return parentalProfileID.MatchString(id) }
func ValidParentalProfileName(name string) bool {
	return strings.TrimSpace(name) == name && len([]rune(name)) > 0 && len([]rune(name)) <= 40 && !strings.ContainsAny(name, "\x00\r\n\t")
}
func NormalizeParentalProfile(p ParentalProfile) ParentalProfile {
	if p.Tiles == nil {
		p.Tiles = map[string]TileBudget{}
	}
	if p.Photos.Limits == nil || p.Photos.Seconds == nil || p.Photos.Extensions == nil || p.Photos.Free == nil {
		p.Photos = p.Photos.Clone()
	}
	if p.ListeningLimits == nil {
		p.ListeningLimits = map[string]int{}
	}
	if p.GameLimits == nil {
		p.GameLimits = map[string]int{}
	}
	if p.ListeningSeconds == nil {
		p.ListeningSeconds = map[string]int64{}
	}
	if p.GameSeconds == nil {
		p.GameSeconds = map[string]int64{}
	}
	if p.ListeningExtensions == nil {
		p.ListeningExtensions = map[string]int{}
	}
	if p.GameExtensions == nil {
		p.GameExtensions = map[string]int{}
	}
	return p
}
func CloneParentalProfile(p ParentalProfile) ParentalProfile {
	out := p
	if p.Appearance.VolumePercent != nil {
		v := *p.Appearance.VolumePercent
		out.Appearance.VolumePercent = &v
	}
	out.QuietWindows = CloneProfileQuietWindows(p.QuietWindows)
	out.Tiles = CloneTileBudgets(p.Tiles)
	out.LibraryRows = append([]string(nil), p.LibraryRows...)
	out.SpotifyItems = append([]string(nil), p.SpotifyItems...)
	out.Photos = p.Photos.Clone()
	copyInt := func(src map[string]int) map[string]int {
		dst := map[string]int{}
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}
	copySecs := func(src map[string]int64) map[string]int64 {
		dst := map[string]int64{}
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}
	out.ListeningLimits = copyInt(p.ListeningLimits)
	out.GameLimits = copyInt(p.GameLimits)
	out.ListeningSeconds = copySecs(p.ListeningSeconds)
	out.GameSeconds = copySecs(p.GameSeconds)
	out.ListeningExtensions = copyInt(p.ListeningExtensions)
	out.GameExtensions = copyInt(p.GameExtensions)
	return out
}
func (p ParentalProfile) Validate() error {
	if len(p.SpotifyItems) > 2000 {
		return fmt.Errorf("too many profile Spotify entries")
	}
	seen := map[string]bool{}
	for _, id := range p.SpotifyItems {
		if len(id) > 150 || !strings.HasPrefix(id, "spotify-") || strings.ContainsAny(id, "\x00\r\n\t ") || seen[id] {
			return fmt.Errorf("invalid profile Spotify entry")
		}
		seen[id] = true
	}
	if err := p.Appearance.Validate(); err != nil {
		return err
	}
	if err := ValidateProfileQuietWindows(p.QuietWindows); err != nil {
		return err
	}
	if !ValidParentalProfileName(p.Name) {
		return fmt.Errorf("invalid profile name")
	}
	for _, limits := range []map[string]int{p.ListeningLimits, p.GameLimits} {
		for d, n := range limits {
			if !ValidParentalWeekdays[d] || n < 0 || n > 1440 {
				return fmt.Errorf("invalid profile limit")
			}
		}
	}
	return nil
}
func (p ParentalProfile) Trim(keepFrom string) ParentalProfile {
	p.Photos = p.Photos.Trim(keepFrom)
	for _, m := range []map[string]int64{p.ListeningSeconds, p.GameSeconds} {
		for d := range m {
			if d < keepFrom {
				delete(m, d)
			}
		}
	}
	for _, m := range []map[string]int{p.ListeningExtensions, p.GameExtensions} {
		for d := range m {
			if d < keepFrom {
				delete(m, d)
			}
		}
	}
	return p
}
func (v ParentalRuntimeState) CurrentProfile() (ParentalProfile, bool) {
	p, ok := v.Profiles[v.ActiveProfile]
	return p, ok && v.ActiveProfile != ""
}

func CloneProfileQuietWindows(in []ParentalQuietWindow) []ParentalQuietWindow {
	out := append([]ParentalQuietWindow{}, in...)
	for i := range out {
		out[i].Weekdays = append([]string(nil), out[i].Weekdays...)
	}
	return out
}
func ValidateProfileQuietWindows(windows []ParentalQuietWindow) error {
	if len(windows) > 14 {
		return fmt.Errorf("maximum 14 profile quiet windows")
	}
	for _, w := range windows {
		if !ValidParentalProfileName(w.Name) || !parentalTimeRE.MatchString(w.Start) || !parentalTimeRE.MatchString(w.End) || w.Start == w.End || len(w.Weekdays) < 1 || len(w.Weekdays) > 7 {
			return fmt.Errorf("invalid profile quiet window")
		}
		seen := map[string]bool{}
		for _, day := range w.Weekdays {
			if !ValidParentalWeekdays[day] || seen[day] {
				return fmt.Errorf("invalid profile quiet weekday")
			}
			seen[day] = true
		}
	}
	return nil
}
