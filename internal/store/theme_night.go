package store

import (
	"errors"
	"time"
)

type ThemeNightSettings struct {
	DayTheme        string `json:"day_theme,omitempty"`
	NightTheme      string `json:"night_theme,omitempty"`
	Mode            string `json:"mode"`
	From            string `json:"from"`
	Until           string `json:"until"`
	DuringQuietTime bool   `json:"duringQuietTime"`
}

func validateThemeNightSettings(overrides map[string]ThemeNightSettings) error {
	if len(overrides) > 128 {
		return errors.New("too many theme night overrides")
	}
	for id, v := range overrides {
		if len(id) > 100 || !homeAppID.MatchString(id) {
			return errors.New("invalid theme ID")
		}
		for _, target := range []string{v.DayTheme, v.NightTheme} {
			if target != "" && (len(target) > 100 || !(validID.MatchString(target) || homeAppID.MatchString(target))) {
				return errors.New("invalid scheduled theme ID")
			}
		}
		if v.Mode != "auto" && v.Mode != "day" && v.Mode != "night" {
			return errors.New("invalid theme night mode")
		}
		for _, value := range []string{v.From, v.Until} {
			if _, err := time.Parse("15:04", value); len(value) != 5 || err != nil {
				return errors.New("theme night times must use HH:MM")
			}
		}
		if v.From == v.Until {
			return errors.New("theme night start and end must differ")
		}
	}
	return nil
}
