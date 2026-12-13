package pluginapps

// Runner HUD layouts are declarative and explicitly bounded: installing an app
// may change text and paint properties, but can NEVER load QML or JavaScript
// from the package into the trusted UI process.
import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

const RunnerHUDAsset = "runner-hud.json"
const MaxRunnerHUDBytes = 4096

type RunnerHUDConfig struct {
	Version int             `json:"version"`
	Cards   []RunnerHUDCard `json:"cards"`
}

type RunnerHUDCard struct {
	Kind        string `json:"kind"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Background  string `json:"background"`
	Border      string `json:"border"`
	ValueColor  string `json:"valueColor"`
	LabelColor  string `json:"labelColor"`
	AccentColor string `json:"accentColor"`
	ValueSize   int    `json:"valueSize"`
	LabelSize   int    `json:"labelSize"`
}

var runnerHUDColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// ValidateRunnerHUD enforces a tiny fixed HUD DSL. These are only colors,
// integer geometry and 3 well-known, read-only counters. No actions or assets.
func ValidateRunnerHUD(raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxRunnerHUDBytes {
		return errors.New("runner HUD exceeds 4 KiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var cfg RunnerHUDConfig
	if err := dec.Decode(&cfg); err != nil {
		return fmt.Errorf("invalid runner HUD: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("runner HUD has trailing data")
	}
	if cfg.Version != 1 || len(cfg.Cards) != 3 {
		return errors.New("runner HUD requires version 1 and exactly three cards")
	}
	seen := make(map[string]bool, 3)
	for i, card := range cfg.Cards {
		switch card.Kind {
		case "meters", "notes", "record":
		default:
			return fmt.Errorf("runner HUD card %d has unsupported kind", i)
		}
		if seen[card.Kind] {
			return errors.New("runner HUD has duplicate counters")
		}
		seen[card.Kind] = true
		if card.X < 224 || card.Y < 0 || card.Width < 72 || card.Width > 180 ||
			card.Height < 38 || card.Height > 64 || card.X+card.Width > 706 ||
			card.Y+card.Height > 76 {
			return fmt.Errorf("runner HUD card %s outside protected top row", card.Kind)
		}
		if card.ValueSize < 16 || card.ValueSize > 36 || card.LabelSize < 8 || card.LabelSize > 18 {
			return fmt.Errorf("runner HUD card %s has invalid font size", card.Kind)
		}
		for _, color := range []string{card.Background, card.Border, card.ValueColor, card.LabelColor, card.AccentColor} {
			if !runnerHUDColor.MatchString(color) {
				return fmt.Errorf("runner HUD card %s has invalid color", card.Kind)
			}
		}
		for j := 0; j < i; j++ {
			other := cfg.Cards[j]
			if card.X < other.X+other.Width && card.X+card.Width > other.X &&
				card.Y < other.Y+other.Height && card.Y+card.Height > other.Y {
				return fmt.Errorf("runner HUD cards %s and %s overlap", card.Kind, other.Kind)
			}
		}
	}
	return nil
}
