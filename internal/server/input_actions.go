package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/gpio"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

// Buttons, dials, remote keys and cards share one set of actions
// (store.ControlActions). This file runs them and owns the freely assigned
// GPIO inputs; the fixed buttons and the volume dial stay in gpio.go.

const (
	inputSeekSeconds   = 30
	titleSelectTimeout = 10 * time.Second
	buttonPINTimeout   = time.Minute
)

type inputRuntime struct {
	mu      sync.Mutex // serialises start and stop
	closers []interface{ Close() error }

	// A profile button asks for this profile's PIN on the display.
	pinMu      sync.Mutex
	pinProfile string
	pinUntil   time.Time
}

// runInputAction runs one action. Limits, quiet times and the maximum volume
// are checked by the commands themselves, as for a touch on the display.
func (a *API) runInputAction(act store.InputAction, reason string) error {
	if act.Do == "" || act.Do == "none" {
		return nil
	}
	a.noteUIActivity()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch act.Do {
	case "play":
		target, err := a.resolveRFIDTarget(store.RFIDBinding{TargetType: act.TargetType, TargetID: act.Target})
		if err != nil {
			return err
		}
		if err := a.playableHere(act.TargetType, act.Target); err != nil {
			return err
		}
		return a.ExecutePlaybackTarget(ctx, target)
	case "album_next":
		return a.turnAlbumDial(ctx, 1)
	case "album_prev":
		return a.turnAlbumDial(ctx, -1)
	case "album_pick":
		return a.turnAlbumDial(ctx, 0)
	case "output_switch":
		return a.switchLocalHeadphones(ctx)
	case "show_address":
		a.showAddress()
		return nil
	case "phone_pair":
		return a.pressPhonePair(ctx)
	case "standby":
		a.toggleStandby(reason)
		return nil
	case "poweroff":
		return a.buttonPoweroff()
	}
	cmd := TransportCommand(act.Do)
	if !slices.Contains(transportCommands, cmd) {
		return fmt.Errorf("unknown input action %q", act.Do)
	}
	return a.executeTransport(ctx, cmd, act.Step)
}

func (a *API) buttonPoweroff() error {
	if a.Connectivity == nil {
		return errors.New("system agent unavailable")
	}
	if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
		log.Printf("button shutdown sound: %v", err)
	}
	// The sound may take up to 25 seconds, so the deadline starts here.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := a.schedulePowerWithReason(ctx, "poweroff", "button")
	if err != nil {
		a.resetShutdownSoundGuard()
	}
	return err
}

// seekBy moves inside the running title of the box or Spotify.
func (a *API) seekBy(ctx context.Context, seconds float64) error {
	if a.nowPlaying().Source == phoneProvider {
		return nil
	}
	if a.spotifyActive() {
		status := a.Spotify.Status()
		if status.Track == nil {
			return nil
		}
		target := max(0, status.Track.PositionMS+int64(seconds*1000))
		if status.Track.DurationMS > 0 {
			target = min(target, status.Track.DurationMS)
		}
		return a.Spotify.Client().Seek(ctx, target)
	}
	if a.Player == nil {
		return nil
	}
	status := a.Player.Status()
	if status.Duration <= 0 {
		return nil
	}
	return a.Player.Execute(core.Command{Action: "seek", Value: max(0, min(status.Duration, status.Position+seconds))})
}

// restartPlayback starts the album or playlist from its first title.
func (a *API) restartPlayback(ctx context.Context, spotifyTarget bool, status spotify.Status) error {
	if spotifyTarget {
		kind, _, _ := strings.Cut(strings.TrimPrefix(status.ContextURI, "spotify:"), ":")
		if kind != "album" && kind != "playlist" {
			return a.Spotify.Client().Seek(ctx, 0)
		}
		return a.ExecutePlaybackTarget(ctx, PlaybackTarget{Provider: "spotify", Type: "spotify-" + kind, URI: status.ContextURI, Restart: true})
	}
	local := a.Player.Status()
	if len(local.Queue) > 1 {
		return a.Player.Execute(core.Command{Action: "select_track", FolderID: local.FolderID, ExpectedSession: &local.PlaybackSession})
	}
	return a.Player.Execute(core.Command{Action: "seek", Value: 0, ExpectedSession: &local.PlaybackSession})
}

// showAddress shows the address of the administration, as a QR code where
// the display supports it.
func (a *API) showAddress() {
	a.oledQRUntil.Store(time.Now().Add(oledQRTime).UnixNano())
	text := smartLocalized(a.boxLanguage() == "de", "The box has no network address.", "Die Box hat keine Netzwerkadresse.")
	if host := a.boxIPv4(); host != "" {
		text = adminLinkURL(host)
	}
	a.publishUIMessage("MuPiBox", text, 10000, "address")
}

func (a *API) boxIPv4() string {
	// No packet is sent: this only asks the kernel which address it would use.
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer conn.Close()
	host, _, _ := net.SplitHostPort(conn.LocalAddr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return ""
	}
	return host
}

// pressProfileKey changes to a child's profile. The PIN is only asked where
// the parents chose it for this button.
func (a *API) pressProfileKey(key store.ProfileKey) error {
	a.noteUIActivity()
	profile, ok := a.parentalRuntimeSnapshot().Profiles[key.Profile]
	if !ok {
		return errors.New("the profile of this button does not exist")
	}
	if key.AskPIN && profile.PINHash != "" {
		a.inputs.pinMu.Lock()
		a.inputs.pinProfile, a.inputs.pinUntil = key.Profile, time.Now().Add(buttonPINTimeout)
		a.inputs.pinMu.Unlock()
		return nil // the display finds the request in touchProfileState
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := a.selectProfileRequest(ctx, parentProfileInput{Action: "select", ID: key.Profile}, nil); err != nil {
		return err
	}
	a.enforceParentalControl(ctx)
	return nil
}

// askedProfile is the profile whose button waits for the PIN, or "".
func (a *API) askedProfile(now time.Time) string {
	a.inputs.pinMu.Lock()
	defer a.inputs.pinMu.Unlock()
	if !now.Before(a.inputs.pinUntil) {
		return ""
	}
	return a.inputs.pinProfile
}

func (a *API) clearAskedProfile() {
	a.inputs.pinMu.Lock()
	a.inputs.pinProfile = ""
	a.inputs.pinMu.Unlock()
}

func (a *API) inputDone(name string, err error) {
	if err != nil {
		log.Printf("input %s: %v", name, err)
	}
}

// StartInputs (re)starts the freely assigned buttons and dials. One that
// cannot be opened does not keep the others from working.
func (a *API) StartInputs() error {
	a.inputs.mu.Lock()
	defer a.inputs.mu.Unlock()
	a.stopInputsLocked()
	if a.Store == nil {
		return nil
	}
	settings, err := a.Store.LoadInputSettings()
	if err != nil {
		return err
	}
	var failed []error
	open := func(c interface{ Close() error }, err error) {
		if err != nil {
			failed = append(failed, err)
			return
		}
		a.inputs.closers = append(a.inputs.closers, c)
	}
	line := func(pin int, high bool) gpio.KeyLine {
		pull := gpio.PullUp
		if high {
			pull = gpio.PullDown
		}
		return gpio.KeyLine{Offset: pin, Pull: pull, ActiveLow: !high}
	}
	key := func(hold int, repeat bool, short, long map[gpio.Press]store.InputAction, lines ...gpio.KeyLine) {
		cfg := gpio.KeyConfig{ChipPath: gpioChipPath, Lines: lines, Hold: time.Duration(hold) * time.Millisecond, Repeat: repeat, HasLong: map[gpio.Press]bool{}}
		used := false
		for press, act := range short {
			used = used || act.Do != "none"
			cfg.HasLong[press] = long[press].Do != "none"
			used = used || cfg.HasLong[press]
		}
		if !used {
			return // the lines stay free for others
		}
		open(gpio.NewKey(a.gpioBackend(), cfg, func(press gpio.Press, isLong bool) {
			if a.stopRingingAlarm() {
				return
			}
			act := short[press]
			if isLong {
				act = long[press]
			}
			a.inputDone("button "+act.Do, a.runInputAction(act, "button"))
		}))
	}
	type actions = map[gpio.Press]store.InputAction
	for _, k := range settings.Keys {
		if k.Pin != 0 {
			key(k.HoldMS, k.Repeat, actions{gpio.PressA: k.Short}, actions{gpio.PressA: k.Long}, line(k.Pin, k.ActiveHigh))
		}
	}
	for _, k := range settings.DoubleKeys {
		if k.PinA != 0 && k.PinB != 0 {
			key(k.HoldMS, k.Repeat, actions{gpio.PressA: k.ShortA, gpio.PressB: k.ShortB, gpio.PressAB: k.ShortBoth},
				actions{gpio.PressA: k.LongA, gpio.PressB: k.LongB, gpio.PressAB: k.LongBoth}, line(k.PinA, k.ActiveHigh), line(k.PinB, k.ActiveHigh))
		}
	}
	for _, d := range settings.Dials {
		dial := &inputDial{settings: d}
		if d.PinA != 0 && d.PinB != 0 {
			open(gpio.NewRotaryManager(a.gpioBackend(), gpio.RotaryConfig{ChipPath: gpioChipPath, ClockOffset: d.PinA, DataOffset: d.PinB, Pull: gpio.PullUp, DebounceMS: 1}, func(step int) {
				act := dial.turn(step, time.Now())
				a.inputDone("dial "+act.Do, a.runInputAction(act, "dial"))
			}))
		}
		if d.PinPress != 0 && d.Press.Do != "none" {
			open(gpio.NewKey(a.gpioBackend(), gpio.KeyConfig{ChipPath: gpioChipPath, Hold: time.Second, Lines: []gpio.KeyLine{line(d.PinPress, false)}}, func(gpio.Press, bool) {
				if a.stopRingingAlarm() {
					return
				}
				if d.Press.Do == "title_select" {
					a.noteUIActivity()
					dial.toggle(time.Now())
					return
				}
				a.inputDone("dial "+d.Press.Do, a.runInputAction(d.Press, "dial"))
			}))
		}
	}
	for _, p := range settings.Profiles {
		if p.Pin != 0 {
			open(gpio.NewKey(a.gpioBackend(), gpio.KeyConfig{ChipPath: gpioChipPath, Hold: time.Second, Lines: []gpio.KeyLine{line(p.Pin, false)}}, func(gpio.Press, bool) {
				a.inputDone("profile button", a.pressProfileKey(p))
			}))
		}
	}
	return errors.Join(failed...)
}

func (a *API) StopInputs() {
	a.inputs.mu.Lock()
	defer a.inputs.mu.Unlock()
	a.stopInputsLocked()
}

func (a *API) stopInputsLocked() {
	for _, c := range a.inputs.closers {
		_ = c.Close()
	}
	a.inputs.closers = nil
}

// inputDial remembers whether the dial chooses titles right now.
type inputDial struct {
	settings store.InputDial
	mu       sync.Mutex
	titles   time.Time // until then
}

func (d *inputDial) toggle(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if now.Before(d.titles) {
		d.titles = time.Time{}
	} else {
		d.titles = now.Add(titleSelectTimeout)
	}
}

func (d *inputDial) turn(step int, now time.Time) store.InputAction {
	d.mu.Lock()
	defer d.mu.Unlock()
	if now.Before(d.titles) {
		d.titles = now.Add(titleSelectTimeout)
		if step > 0 {
			return store.InputAction{Do: "next"}
		}
		return store.InputAction{Do: "previous"}
	}
	if step > 0 {
		return d.settings.Right
	}
	return d.settings.Left
}

// inputPinConflicts names every line of the free inputs that something else
// uses: the box settings, a card reader or the boot configuration.
func inputPinConflicts(box store.BoxSettings, users gpioUsers) map[int]string {
	inputs := users.inputs
	inventory := bootGPIOInventory(box, gpioUsers{readers: users.readers})
	conflicts := map[int]string{}
	for _, p := range inputs.Pins() {
		for _, pin := range inventory.Pins {
			if pin.BCM != p.Pin {
				continue
			}
			if len(pin.Assignments) > 0 {
				conflicts[p.Pin] = pin.Assignments[0].Owner
			}
			if inventory.SPIEnabled && p.Pin >= 7 && p.Pin <= 11 && conflicts[p.Pin] == "" {
				conflicts[p.Pin] = "SPI"
			}
		}
	}
	return conflicts
}

// checkInputPins refuses box settings that take a line of a free input or of
// a further card reader. A conflict that was there before does not block
// saving something else.
func (a *API) checkInputPins(current, next store.BoxSettings) error {
	users, err := a.gpioUsers()
	if err != nil {
		log.Printf("input settings: %v", err)
		return nil
	}
	for _, conflicts := range []func(store.BoxSettings, gpioUsers) map[int]string{inputPinConflicts, readerLineConflicts} {
		before := conflicts(current, users)
		for pin, owner := range conflicts(next, users) {
			if before[pin] == "" {
				return fmt.Errorf("GPIO %d of %s is used by a button, a dial or a card reader", pin, owner)
			}
		}
	}
	return nil
}

func (a *API) registerInputRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/inputs", a.getInputs)
	mux.HandleFunc("PUT /api/admin/inputs", a.putInputs)
}

func (a *API) getInputs(w http.ResponseWriter, _ *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	settings, err := a.Store.LoadInputSettings()
	if err != nil {
		problem(w, 500, err)
		return
	}
	// The names of the media, as in the list of cards.
	labels := map[string]string{}
	label := func(acts ...store.InputAction) {
		for _, act := range acts {
			if act.Do == "play" {
				labels[act.TargetType+":"+act.Target], _ = a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: act.TargetType, TargetID: act.Target})
			}
		}
	}
	for _, k := range settings.Keys {
		label(k.Short, k.Long)
	}
	for _, k := range settings.DoubleKeys {
		label(k.ShortA, k.ShortB, k.ShortBoth, k.LongA, k.LongB, k.LongBoth)
	}
	for _, d := range settings.Dials {
		label(d.Press)
	}
	box, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		problem(w, 500, err)
		return
	}
	users, err := a.gpioUsers()
	if err != nil {
		problem(w, 500, err)
		return
	}
	jsonResponse(w, 200, map[string]any{
		"settings": settings, "labels": labels, "conflicts": inputPinConflicts(box, users),
		"actions": store.ButtonActions, "dial_actions": store.DialTurns,
		"max_keys": store.MaxInputKeys, "max_double_keys": store.MaxInputDoubleKeys, "max_dials": store.MaxInputDials,
	})
}

func (a *API) putInputs(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	var v store.InputSettings
	if err := decode(w, r, &v); err != nil {
		problem(w, 400, err)
		return
	}
	v, err := v.Normalize()
	if err != nil {
		problem(w, 400, err)
		return
	}
	box, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		problem(w, 500, err)
		return
	}
	users, err := a.gpioUsers()
	if err != nil {
		problem(w, 500, err)
		return
	}
	users.inputs = v
	for pin, owner := range inputPinConflicts(box, users) {
		problem(w, 409, fmt.Errorf("GPIO %d is used by %s", pin, owner))
		return
	}
	profiles := a.parentalRuntimeSnapshot().Profiles
	libs, err := a.childLibraries()
	if err != nil {
		problem(w, 500, err)
		return
	}
	for _, p := range v.Profiles {
		// The button of a child in the bin waits for its return.
		_, binned := libs.Bin[p.Profile]
		if _, ok := profiles[p.Profile]; !ok && !binned {
			problem(w, 400, errors.New("unknown profile"))
			return
		}
	}
	if err := a.Store.SaveInputSettings(v); err != nil {
		problem(w, 500, err)
		return
	}
	if err := a.StartInputs(); err != nil {
		log.Printf("inputs: %v", err)
		problem(w, 502, errors.New("saved, but a GPIO line could not be opened"))
		return
	}
	a.getInputs(w, r)
}
