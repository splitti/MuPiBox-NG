package pluginapps

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"unicode"
	"unicode/utf8"
)

// StatusBar declares what an app may show in the display's status bar. It is
// part of the signed package: at runtime the app only picks one of these
// symbols and a short text. Older boxes ignore the block, so it needs no new
// permission; instead parents approve it per app.
type StatusBar struct {
	Icons     []StatusBarIcon  `json:"icons"`
	Tap       *StatusBarAction `json:"tap,omitempty"`
	LongPress *StatusBarAction `json:"longPress,omitempty"`
}

type StatusBarIcon struct {
	ID     string `json:"id"`
	Symbol string `json:"symbol"` // a symbol built into the display
	Label  string `json:"label"`  // spoken and shown name
}

// StatusBarAction is carried out by the box, never by app code.
type StatusBarAction struct {
	Type string `json:"type"` // open, info or homeassistant
	// Target and Command name a Home Assistant target the parents already
	// allowed for this app.
	Target  string `json:"target,omitempty"`
	Command string `json:"command,omitempty"`
}

var statusBarSymbols = []string{"animal", "bell", "book", "game", "heart", "info", "light", "moon", "music", "radio", "star"}

var (
	statusBarID     = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	statusBarTarget = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)
)

// PlainStatusText accepts short, single-line text without control or
// direction-changing characters.
func PlainStatusText(text string, limit int) bool {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit {
		return false
	}
	for _, r := range text {
		if !unicode.IsGraphic(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

func validateStatusBar(a Manifest) error {
	bar := a.StatusBar
	if bar == nil {
		return nil
	}
	if len(bar.Icons) < 1 || len(bar.Icons) > 4 {
		return errors.New("statusBar needs one to four icons")
	}
	seen := map[string]bool{}
	for _, icon := range bar.Icons {
		if !statusBarID.MatchString(icon.ID) || seen[icon.ID] {
			return errors.New("statusBar icon id is invalid or used twice")
		}
		seen[icon.ID] = true
		if !slices.Contains(statusBarSymbols, icon.Symbol) {
			return errors.New("statusBar symbol is unknown")
		}
		if icon.Label == "" || !PlainStatusText(icon.Label, 30) {
			return errors.New("statusBar label is invalid")
		}
	}
	for _, action := range []*StatusBarAction{bar.Tap, bar.LongPress} {
		if action == nil {
			continue
		}
		switch action.Type {
		case "open", "info":
			if action.Target != "" || action.Command != "" {
				return errors.New("statusBar action takes no target")
			}
		case "homeassistant":
			if !hasPermission(a.Permissions, "homeassistant") || !statusBarTarget.MatchString(action.Target) || !statusBarTarget.MatchString(action.Command) {
				return errors.New("statusBar homeassistant action needs the permission, a target and a command")
			}
		default:
			return errors.New("statusBar action type is unknown")
		}
	}
	return nil
}

// Fingerprint changes whenever anything parents approved changes.
func (s *StatusBar) Fingerprint() string {
	if s == nil {
		return ""
	}
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// StatusBarGrant is the parents' approval, kept apart from the presentation
// so that saving other app settings never changes it.
type StatusBarGrant struct {
	Block string `json:"block"` // fingerprint of the approved declaration
	// Profiles limits the symbol to these profiles; empty means all.
	Profiles []string `json:"profiles,omitempty"`
}

func (m *Manager) statusBarGrantPath(id string) string {
	return filepath.Join(m.Root, "host-settings", id+".statusbar.json")
}

// StatusBarGrantFor returns the approval that still fits the installed app.
func (m *Manager) StatusBarGrantFor(a App) (StatusBarGrant, bool) {
	var grant StatusBarGrant
	if a.StatusBar == nil || validateStatusBar(a.Manifest) != nil {
		return grant, false
	}
	raw, err := os.ReadFile(m.statusBarGrantPath(a.ID))
	if err != nil || json.Unmarshal(raw, &grant) != nil || grant.Block != a.StatusBar.Fingerprint() {
		return StatusBarGrant{}, false
	}
	return grant, true
}

// SetStatusBarGrant approves exactly the declaration with this fingerprint,
// the one the parent saw, or withdraws the approval.
func (m *Manager) SetStatusBarGrant(id, block string, enabled bool, profiles []string) error {
	a, err := m.Lookup(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !enabled {
		if err := os.Remove(m.statusBarGrantPath(id)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if a.StatusBar == nil || block != a.StatusBar.Fingerprint() {
		return errors.New("the app's status bar declaration has changed; review it again")
	}
	if len(profiles) > 16 || slices.ContainsFunc(profiles, func(p string) bool { return !statusBarTarget.MatchString(p) }) {
		return errors.New("invalid profile list")
	}
	raw, err := json.Marshal(StatusBarGrant{Block: block, Profiles: profiles})
	if err != nil {
		return err
	}
	return m.writeHostSetting(m.statusBarGrantPath(id), raw)
}
