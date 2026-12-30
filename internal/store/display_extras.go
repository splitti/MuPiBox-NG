package store

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DisplayExtras are the small display options of 1.2.1. They live under their
// own settings key, so older versions neither read nor reject them; the zero
// value is the behaviour from before.
type DisplayExtras struct {
	LimitTitle string `json:"limit_title"`
	LimitText  string `json:"limit_text"`
	QuietTitle string `json:"quiet_title"`
	QuietText  string `json:"quiet_text"`
	// LockQR: holding the lock screen's corner shows the admin address.
	LockQR bool `json:"lock_qr"`
	// ClockStyle "analog" draws a dial in the status bar; "" keeps digits.
	ClockStyle string `json:"clock_style"`
	// StartCategory is the category the display opens with; "" is the
	// overview, or the first tab of the classic home.
	StartCategory string `json:"start_category"`
	// Mirror flips the whole picture for boxes built with a mirrored panel:
	// "" none, "x" left to right, "y" top to bottom.
	Mirror string `json:"mirror"`
	// HidePowerWarning keeps the under-voltage sign off the display.
	HidePowerWarning bool `json:"hide_power_warning"`
	// ReadNames speaks the name of the cover a swipe comes to rest on:
	// "" off, "pause" stops the music for it, "keep" speaks over it.
	ReadNames string `json:"read_names"`
	// Cover Flow: dragging past an end goes on at the other one, no scroll
	// bar, no names, and two fingers up hide the header.
	CoverLoop          bool `json:"cover_loop"`
	CoverHideScrollbar bool `json:"cover_hide_scrollbar"`
	CoverHideNames     bool `json:"cover_hide_names"`
	CoverFullscreen    bool `json:"cover_fullscreen"`
	// RoundControl puts one round control in place of the player's buttons:
	// "" off, "classic", "kids" or "neon".
	RoundControl string `json:"round_control"`
	// KeyLock shows a padlock that blocks touches until it is held for three
	// seconds: "" off, "hold", or "pin" to also ask for the parents' PIN.
	KeyLock string `json:"key_lock"`
}

const (
	displayExtrasSetting = "display.extras"
	lockTitleRunes       = 60
	lockTextRunes        = 160
)

// plainLine drops control characters and line breaks.
func plainLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s))
}

// Normalize cleans the texts and refuses what does not fit.
func (v *DisplayExtras) Normalize() error {
	for _, f := range []struct {
		text  *string
		runes int
	}{{&v.LimitTitle, lockTitleRunes}, {&v.LimitText, lockTextRunes}, {&v.QuietTitle, lockTitleRunes}, {&v.QuietText, lockTextRunes}} {
		*f.text = plainLine(*f.text)
		if utf8.RuneCountInString(*f.text) > f.runes {
			return errors.New("the text is too long")
		}
	}
	if v.ClockStyle != "" && v.ClockStyle != "analog" || v.Mirror != "" && v.Mirror != "x" && v.Mirror != "y" || v.ReadNames != "" && v.ReadNames != "pause" && v.ReadNames != "keep" ||
		v.RoundControl != "" && v.RoundControl != "classic" && v.RoundControl != "kids" && v.RoundControl != "neon" ||
		v.KeyLock != "" && v.KeyLock != "hold" && v.KeyLock != "pin" {
		return errors.New("unknown setting value")
	}
	if len(v.StartCategory) > 200 {
		return errors.New("unknown setting value")
	}
	return nil
}

func (s *Store) DisplayExtras() (DisplayExtras, error) {
	var out DisplayExtras
	err := s.loadJSONSetting(displayExtrasSetting, &out)
	return out, err
}

func (s *Store) SaveDisplayExtras(v DisplayExtras) error {
	if err := v.Normalize(); err != nil {
		return err
	}
	return s.saveStructSetting(displayExtrasSetting, v)
}
