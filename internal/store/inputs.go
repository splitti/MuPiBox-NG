package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Freely assigned buttons and dials have their own settings key: a save from
// another Admin page cannot wipe them, and an older release after a rollback
// never sees them.
const inputSettingKey = "input.gpio"

const (
	MaxInputKeys       = 6
	MaxInputDoubleKeys = 2
	MaxInputDials      = 5
)

// InputAction is what a button, a dial, a remote key or a card does.
type InputAction struct {
	Do string `json:"do"`
	// Step is the volume step in percent, 0 is the step of the box.
	Step int `json:"step,omitempty"`
	// TargetType and Target name the medium of "play", as for a card.
	TargetType string `json:"target_type,omitempty"`
	Target     string `json:"target,omitempty"`
}

// ControlActions run without further data, from every kind of input.
var ControlActions = []string{
	"play_pause", "next", "previous", "restart", "forward", "rewind", "volume_up", "volume_down",
	"shuffle", "repeat", "stop", "output_switch", "show_address",
}

// ButtonActions adds what only a button built into the box may do.
var ButtonActions = append(append([]string{"none"}, ControlActions...), "play", "phone_pair", "standby", "poweroff")

// DialTurns are the actions of one direction of a dial.
var DialTurns = []string{"none", "volume_up", "volume_down", "next", "previous", "album_next", "album_prev"}

// InputKey is one freely assigned button.
type InputKey struct {
	Name string `json:"name,omitempty"`
	Pin  int    `json:"pin"`
	// ActiveHigh is for touch modules that switch to 3.3 V instead of ground.
	ActiveHigh bool        `json:"active_high,omitempty"`
	Short      InputAction `json:"short"`
	Long       InputAction `json:"long"`
	HoldMS     int         `json:"hold_ms"`
	Repeat     bool        `json:"repeat,omitempty"`
}

// InputDoubleKey is two buttons with six actions.
type InputDoubleKey struct {
	Name       string      `json:"name,omitempty"`
	PinA       int         `json:"pin_a"`
	PinB       int         `json:"pin_b"`
	ActiveHigh bool        `json:"active_high,omitempty"`
	ShortA     InputAction `json:"short_a"`
	ShortB     InputAction `json:"short_b"`
	ShortBoth  InputAction `json:"short_both"`
	LongA      InputAction `json:"long_a"`
	LongB      InputAction `json:"long_b"`
	LongBoth   InputAction `json:"long_both"`
	HoldMS     int         `json:"hold_ms"`
	Repeat     bool        `json:"repeat,omitempty"`
}

// InputDial is a rotary encoder with free actions. The volume dial of
// RotarySettings stays as it is.
type InputDial struct {
	Name     string      `json:"name,omitempty"`
	PinA     int         `json:"pin_a"`
	PinB     int         `json:"pin_b"`
	PinPress int         `json:"pin_press"`
	Right    InputAction `json:"right"`
	Left     InputAction `json:"left"`
	// Press may also be "title_select": the dial chooses titles until it is
	// pressed again or not touched for ten seconds.
	Press InputAction `json:"press"`
}

// ProfileKey switches to a child's profile.
type ProfileKey struct {
	Profile string `json:"profile"`
	Pin     int    `json:"pin"`
	AskPIN  bool   `json:"ask_pin,omitempty"` // on the display, if the profile has one
}

type InputSettings struct {
	Keys       []InputKey       `json:"keys"`
	DoubleKeys []InputDoubleKey `json:"double_keys"`
	Dials      []InputDial      `json:"dials"`
	Profiles   []ProfileKey     `json:"profiles"`
}

// InputPin is one GPIO line used by these settings.
type InputPin struct {
	Pin   int
	Owner string
}

// Pins lists every configured line, also of inputs that are not complete yet.
func (s InputSettings) Pins() []InputPin {
	var pins []InputPin
	add := func(pin int, name, kind string, n int, part string) {
		if pin == 0 {
			return
		}
		if name == "" {
			name = fmt.Sprintf("%s %d", kind, n+1)
		}
		pins = append(pins, InputPin{pin, name + part})
	}
	for i, k := range s.Keys {
		add(k.Pin, k.Name, "Button", i, "")
	}
	for i, k := range s.DoubleKeys {
		add(k.PinA, k.Name, "Double button", i, " A")
		add(k.PinB, k.Name, "Double button", i, " B")
	}
	for i, d := range s.Dials {
		add(d.PinA, d.Name, "Dial", i, " A")
		add(d.PinB, d.Name, "Dial", i, " B")
		add(d.PinPress, d.Name, "Dial", i, " press")
	}
	for i, p := range s.Profiles {
		add(p.Pin, "", "Profile button", i, "")
	}
	return pins
}

func (a *InputAction) normalize(allowed []string) error {
	if a.Do == "" {
		a.Do = "none"
	}
	if !slices.Contains(allowed, a.Do) {
		return errors.New("unknown input action")
	}
	if a.Do != "volume_up" && a.Do != "volume_down" {
		a.Step = 0
	}
	if a.Step < 0 || a.Step > 10 {
		return errors.New("volume step must be 1..10")
	}
	if a.Do != "play" {
		a.TargetType, a.Target = "", ""
		return nil
	}
	a.TargetType, a.Target = strings.TrimSpace(a.TargetType), strings.TrimSpace(a.Target)
	if !BindableRFIDTargetType(a.TargetType) || a.TargetType == "player-action" || a.TargetType == "reward-daily-time" || a.TargetType == "community-app" {
		return errors.New("this medium cannot be started by a button")
	}
	if a.Target == "" || len(a.Target) > 512 {
		return errors.New("a medium is required")
	}
	return nil
}

func normalizeInputName(name *string) error {
	*name = strings.TrimSpace(*name)
	if len([]rune(*name)) > 40 || strings.ContainsAny(*name, "\x00\r\n\t") {
		return errors.New("input name must be one line of at most 40 characters")
	}
	return nil
}

func normalizeHold(ms *int) error {
	if *ms == 0 {
		*ms = 1000
	}
	if *ms < 500 || *ms > 3000 {
		return errors.New("hold time must be 500..3000 ms")
	}
	return nil
}

// Normalize validates the settings and returns them in their stored form.
// Conflicts with other hardware are checked where that is known.
func (s InputSettings) Normalize() (InputSettings, error) {
	if len(s.Keys) > MaxInputKeys || len(s.DoubleKeys) > MaxInputDoubleKeys || len(s.Dials) > MaxInputDials || len(s.Profiles) > MaxParentalProfiles {
		return s, errors.New("too many inputs")
	}
	// Never nil: the Admin page gets lists. Copies, so the caller's stay as they are.
	s.Keys = append([]InputKey{}, s.Keys...)
	s.DoubleKeys = append([]InputDoubleKey{}, s.DoubleKeys...)
	s.Dials = append([]InputDial{}, s.Dials...)
	s.Profiles = append([]ProfileKey{}, s.Profiles...)
	press := append([]string{"title_select", "album_pick"}, ButtonActions...)
	for i := range s.Keys {
		k := &s.Keys[i]
		if err := errors.Join(normalizeInputName(&k.Name), normalizeHold(&k.HoldMS), k.Short.normalize(ButtonActions), k.Long.normalize(ButtonActions)); err != nil {
			return s, err
		}
	}
	for i := range s.DoubleKeys {
		k := &s.DoubleKeys[i]
		if err := errors.Join(normalizeInputName(&k.Name), normalizeHold(&k.HoldMS)); err != nil {
			return s, err
		}
		for _, a := range []*InputAction{&k.ShortA, &k.ShortB, &k.ShortBoth, &k.LongA, &k.LongB, &k.LongBoth} {
			if err := a.normalize(ButtonActions); err != nil {
				return s, err
			}
		}
	}
	for i := range s.Dials {
		d := &s.Dials[i]
		if err := errors.Join(normalizeInputName(&d.Name), d.Right.normalize(DialTurns), d.Left.normalize(DialTurns), d.Press.normalize(press)); err != nil {
			return s, err
		}
	}
	profiles := map[string]bool{}
	for _, p := range s.Profiles {
		if !ValidParentalProfileID(p.Profile) || profiles[p.Profile] {
			return s, errors.New("every profile can have one button")
		}
		profiles[p.Profile] = true
	}
	used := map[int]bool{}
	for _, p := range s.Pins() {
		if p.Pin < 2 || p.Pin > 27 {
			return s, fmt.Errorf("GPIO %d is not on the header", p.Pin)
		}
		if used[p.Pin] {
			return s, fmt.Errorf("GPIO %d is used twice", p.Pin)
		}
		used[p.Pin] = true
	}
	return s, nil
}

// LoadInputSettings returns empty lists when nothing was saved.
func (s *Store) LoadInputSettings() (InputSettings, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, inputSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return InputSettings{}.Normalize()
	}
	if err != nil {
		return InputSettings{}, err
	}
	var v InputSettings
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return InputSettings{}, err
	}
	return v.Normalize()
}

func (s *Store) SaveInputSettings(v InputSettings) error {
	v, err := v.Normalize()
	if err != nil {
		return err
	}
	return s.saveStructSetting(inputSettingKey, v)
}
