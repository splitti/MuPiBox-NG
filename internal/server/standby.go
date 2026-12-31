package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/store"
)

// Standby: with power.standby_enabled a short press of the power button puts
// the box into a minimum-power state instead of shutting it down, and the
// next short press wakes it within a second. In standby playback is paused,
// the display backlight is off, touch input is grabbed by the backend (the
// frozen UI never sees it, so nothing queues up for the wake), the UI's
// cgroup is frozen (no CPU, no polling), the Pi's LEDs are off, the CPU runs
// the powersave governor and Wi-Fi uses power save; the button LED keeps
// power.standby_led_percent. A held button (also on MuPiHAT) requests a
// clean shutdown after standbyLongPress; the normal gpio-poweroff overlay
// performs the final power cut after Linux has halted. Hardware-specific
// forced power cuts, if any, remain independent of this gesture. With a
// MuPiHAT on battery, a box in standby still shuts down at
// power.standby_battery_shutdown_percent.

var (
	standbyLongPress      = 2 * time.Second
	standbyToggleDebounce = time.Second
	// standbyUIBlackWait bounds the wait for the UI to draw its black
	// standby overlay before it is frozen.
	standbyUIBlackWait = 2 * time.Second
)

const (
	keyPower  = 116
	evKey     = 1
	evIOCGRAB = 0x40044590 // _IOW('E', 0x90, int)
)

type standbyState struct {
	mu                  sync.Mutex
	active              bool
	since               time.Time
	touch               []*os.File
	lastToggle          time.Time
	wokeAt              time.Time // end of the last standby
	pressedAt           time.Time
	longFired           bool
	shutdownPending     bool // a recognized hold is already scheduling poweroff
	shutdownScheduledAt time.Time
	pressGen            uint64
	started             bool // StartStandbyManager ran: log the backend stop
	// uiBlack asks the UI (through /api/ui-state) to cover the screen in
	// black. Displays without a Linux backlight device keep their
	// backlight on in standby, and a frozen UI would otherwise keep
	// showing its last frame. uiPolls counts the UI's ui-state requests.
	uiBlack atomic.Bool
	uiPolls atomic.Uint64
}

// blankUIBeforeFreeze raises the black overlay flag and waits until the UI
// has fetched it twice (it polls every 500 ms) plus a frame, or for
// standbyUIBlackWait when no UI is polling.
func (a *API) blankUIBeforeFreeze() {
	start := a.standby.uiPolls.Load()
	a.standby.uiBlack.Store(true)
	if standbyUIBlackWait <= 0 {
		return
	}
	deadline := time.Now().Add(standbyUIBlackWait)
	for time.Now().Before(deadline) {
		if a.standby.uiPolls.Load() >= start+2 {
			time.Sleep(250 * time.Millisecond)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Hooks for tests.
var (
	inputDevicesFile = "/proc/bus/input/devices"
	devInputDir      = "/dev/input"
	grabInput        = func(path string) (*os.File, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		if err := setInputGrab(file, 1); err != nil {
			file.Close()
			return nil, err
		}
		return file, nil
	}
	releaseInput = func(file *os.File) {
		_ = setInputGrab(file, 0)
		_ = file.Close()
	}
)

// setInputGrab issues EVIOCGRAB without File.Fd, which would switch the
// descriptor to blocking mode; touch remains exclusively grabbed until
// the physical power button wakes the box and the descriptor is closed.
func setInputGrab(file *os.File, grab int) error {
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	if err := conn.Control(func(fd uintptr) { ioctlErr = unix.IoctlSetInt(int(fd), evIOCGRAB, grab) }); err != nil {
		return err
	}
	return ioctlErr
}

type inputDevice struct {
	Name  string
	Event string
	key   *big.Int
	abs   *big.Int
}

func parseInputBitmap(words string) *big.Int {
	// /proc/bus/input/devices prints the bitmap as long words, highest first.
	bits := new(big.Int)
	fields := strings.Fields(words)
	wordBits := uint(unsafe.Sizeof(uintptr(0)) * 8)
	for _, field := range fields {
		word, ok := new(big.Int).SetString(field, 16)
		if !ok {
			return new(big.Int)
		}
		bits.Lsh(bits, wordBits).Or(bits, word)
	}
	return bits
}

func parseInputDevices(raw string) []inputDevice {
	var devices []inputDevice
	current := inputDevice{key: new(big.Int), abs: new(big.Int)}
	flush := func() {
		if current.Event != "" {
			devices = append(devices, current)
		}
		current = inputDevice{key: new(big.Int), abs: new(big.Int)}
	}
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "N: Name="):
			current.Name = strings.Trim(strings.TrimPrefix(line, "N: Name="), `"`)
		case strings.HasPrefix(line, "H: Handlers="):
			for _, handler := range strings.Fields(strings.TrimPrefix(line, "H: Handlers=")) {
				if strings.HasPrefix(handler, "event") {
					current.Event = handler
				}
			}
		case strings.HasPrefix(line, "B: KEY="):
			current.key = parseInputBitmap(strings.TrimPrefix(line, "B: KEY="))
		case strings.HasPrefix(line, "B: ABS="):
			current.abs = parseInputBitmap(strings.TrimPrefix(line, "B: ABS="))
		}
	}
	flush()
	return devices
}

// isTouchscreen: multitouch position (ABS_MT_POSITION_X) or a single-touch
// panel (ABS_X plus BTN_TOUCH).
func (d inputDevice) isTouchscreen() bool {
	return d.abs.Bit(0x35) == 1 || (d.abs.Bit(0) == 1 && d.key.Bit(0x14a) == 1)
}

// isPowerButton matches the gpio-shutdown overlay's key device. HDMI CEC
// devices also report KEY_POWER and must not count.
func (d inputDevice) isPowerButton() bool {
	name := strings.ToLower(d.Name)
	return d.key.Bit(keyPower) == 1 && (strings.Contains(name, "shutdown_button") || strings.Contains(name, "gpio-shutdown") || strings.Contains(name, "gpio_keys") || strings.Contains(name, "gpio-keys"))
}

func listInputDevices() []inputDevice {
	raw, err := os.ReadFile(inputDevicesFile)
	if err != nil {
		return nil
	}
	return parseInputDevices(string(raw))
}

// StandbyActive reports whether the box is in standby.
func (a *API) StandbyActive() bool {
	a.standby.mu.Lock()
	defer a.standby.mu.Unlock()
	return a.standby.active
}

func (a *API) standbySettings() store.BoxSettings {
	settings, err := a.currentSettings()
	if err != nil {
		return store.BoxSettings{}
	}
	return settings
}

// EnterStandby pauses playback and switches everything that can be switched
// off. It is a no-op when already in standby.
func (a *API) EnterStandby(reason string) error {
	return a.enterStandbyIf(reason, nil)
}

// standbyMusicAssistantWait bounds how long an unreachable Music Assistant
// server can delay standby.
var standbyMusicAssistantWait = 3 * time.Second

// pauseMusicAssistantForStandby pauses the queue that plays on this box.
// Standby freezes the player; without the pause Music Assistant would go on
// reporting a playing title for minutes. Standby never depends on the result.
func (a *API) pauseMusicAssistantForStandby(wait time.Duration) {
	if state, _, active := a.sendspinPlaybackSnapshot(); !active || (state != "playing" && state != "buffering") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.controlLocalMusicAssistant(ctx, "pause") }()
	select {
	case err := <-done:
		if err != nil {
			log.Printf("standby: Music Assistant not paused: %v", err)
		}
	case <-ctx.Done():
		// The command may still wait for a running status check.
		log.Printf("standby: Music Assistant not paused within %s", wait)
	}
}

// An idle transition must not pause newly started playback or enter standby
// after a wake while the UI was being blanked. Manual standby is unchanged.
func (a *API) enterStandbyIf(reason string, guard func() bool) error {
	if guard == nil && !a.StandbyActive() {
		// Before the standby lock: this waits for the network.
		a.pauseMusicAssistantForStandby(standbyMusicAssistantWait)
	}
	a.standby.mu.Lock()
	defer a.standby.mu.Unlock()
	if a.standby.active {
		return nil
	}
	if guard != nil && !guard() {
		return errIdleSequenceChanged
	}
	settings := a.standbySettings()
	if a.Player != nil {
		status := a.Player.Status()
		log.Printf("standby: entering: player state=%s chapter=%d/%d volume=%d", status.State, status.Index+1, len(status.Queue), status.Volume)
	}
	a.studioStop()    // microphone must never keep recording or amplifying during standby
	now := time.Now() // identifies this standby (since)
	if guard == nil && a.Player != nil && a.Player.Status().State == "playing" {
		_ = a.Player.Execute(core.Command{Action: "pause"})
	}
	if guard == nil && a.Spotify != nil && a.Spotify.Status().Playing() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = a.Spotify.Client().Pause(ctx)
		cancel()
	}
	if guard == nil {
		a.phoneStream().Yield()
	}
	a.blankUIBeforeFreeze()
	if guard != nil && !guard() {
		a.standby.uiBlack.Store(false)
		return errIdleSequenceChanged
	}
	// A display already off with its signal: standby takes over, and its
	// exit starts the UI again.
	a.dropDisplaySignalState()
	for _, device := range listInputDevices() {
		if !device.isTouchscreen() {
			continue
		}
		file, err := grabInput(filepath.Join(devInputDir, device.Event))
		if err != nil {
			log.Printf("standby: touch %q not disabled: %v", device.Name, err)
			continue
		}
		// Idle- and button-triggered standby both suppress touch input. Only
		// power.standby_touch_wake reads the grabbed device, so the waking
		// tap never reaches the frozen UI.
		log.Printf("standby: touch grabbed name=%q event=%s touch_wake=%t", device.Name, device.Event, settings.Power.StandbyTouchWake)
		a.standby.touch = append(a.standby.touch, file)
		if settings.Power.StandbyTouchWake {
			go a.watchStandbyTouchWake(file, now, standbyTouchWakeSettle, standbyTouchWakeLift)
		}
	}
	_, _ = a.SetLEDBrightness(settings.Power.StandbyLEDPercent)
	var hostErr error
	if a.Connectivity != nil {
		brightness, _ := store.EffectiveDisplayBrightnessAt(settings.Display, time.Now())
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		hostErr = a.Connectivity.SetStandbyHost(ctx, connectivity.StandbyHost{Active: true, DisplayBrightness: brightness, USBWiFiOff: settings.Power.StandbyUSBWiFiOff, BluetoothOff: settings.Power.StandbyBluetoothOff, SignalOff: signalOffWanted(settings)})
		cancel()
	}
	a.standby.active, a.standby.since = true, now
	a.internetStandby.Store(true)
	log.Printf("standby: entered (%s)", reason)
	notePowerEvent("standby-on (" + reason + ")")
	if hostErr != nil {
		log.Printf("standby: host side incomplete: %v", hostErr)
	}
	return hostErr
}

// ExitStandby restores the box; the UI is thawed and woken.
func (a *API) ExitStandby(reason string) error {
	return a.exitStandby(reason, time.Time{})
}

// exitStandby leaves standby; a non-zero since only leaves the standby that
// began then, so a late touch cannot end a newer standby.
func (a *API) exitStandby(reason string, since time.Time) error {
	a.standby.mu.Lock()
	defer a.standby.mu.Unlock()
	if !a.standby.active || !since.IsZero() && !a.standby.since.Equal(since) {
		return nil
	}
	// Checks were rare during standby; have a current result when the UI
	// shows Home again.
	a.internetStandby.Store(false)
	a.RequestInternetCheck()
	settings := a.standbySettings()
	now := time.Now()
	// The UI is still frozen: its first poll after the thaw already sees
	// the overlay lifted.
	a.standby.uiBlack.Store(false)
	var hostErr error
	if a.Connectivity != nil {
		brightness, _ := store.EffectiveDisplayBrightnessAt(settings.Display, now)
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		hostErr = a.Connectivity.SetStandbyHost(ctx, connectivity.StandbyHost{
			Active: false, PerformanceMode: settings.System.PerformanceMode,
			DisplayBrightness: brightness, WiFiPowerSave: settings.WiFi.PowerSave,
		})
		cancel()
	}
	// Release touch only after the UI is thawed: nothing touched during
	// standby reaches it.
	grabbed := len(a.standby.touch)
	for _, file := range a.standby.touch {
		releaseInput(file)
	}
	a.standby.touch = nil
	available := 0
	for _, device := range listInputDevices() {
		if device.isTouchscreen() {
			available++
		}
	}
	log.Printf("standby: touch released (grabs=%d, evdev touch devices=%d)", grabbed, available)
	for _, device := range listInputDevices() {
		if device.isTouchscreen() {
			log.Printf("standby: wake touchscreen name=%q event=%s", device.Name, device.Event)
		}
	}
	if a.Player != nil {
		status := a.Player.Status()
		log.Printf("standby: wake player state=%s chapter=%d/%d volume=%d", status.State, status.Index+1, len(status.Queue), status.Volume)
	}
	if available == 0 {
		log.Printf("standby: WARNING no touchscreen detected after wake; check DSI overlay and touch driver")
	}
	_, _ = a.SetLEDBrightness(store.EffectiveIlluminationBrightnessAt(settings.Display, settings.Illumination, false, now))
	a.noteUIActivity() // the UI resets its idle timer and wakes its display state
	a.standby.active = false
	a.standby.wokeAt = time.Now()
	// A session paused by standby must resume at the box volume, whoever
	// resumes it (box, phone, Connect).
	go a.pushBoxVolumeToSpotify("standby left")
	log.Printf("standby: left after %s (%s)", now.Sub(a.standby.since).Round(time.Second), reason)
	notePowerEvent("standby-off (" + reason + ")")
	if hostErr != nil {
		log.Printf("standby: host side incomplete: %v", hostErr)
	}
	return hostErr
}

var (
	// standbyTouchWakeSettle ignores touches that begin right after the
	// touchscreen was grabbed.
	standbyTouchWakeSettle = time.Second
	// standbyTouchWakeLift bounds the wait for the waking finger to lift.
	standbyTouchWakeLift = 2 * time.Second
)

// watchStandbyTouchWake reads a touchscreen that standby holds grabbed (only
// with power.standby_touch_wake). The grab keeps every event from the frozen
// UI, so the whole waking tap stays here: a new touch arms the wake and the
// box wakes when the finger lifts, or after standbyTouchWakeLift. A finger
// that was already on the glass does not start a new touch. ExitStandby
// closes the file, which ends the read; it uses no timer while waiting.
func (a *API) watchStandbyTouchWake(file *os.File, since time.Time, settle, lift time.Duration) {
	armedAt := time.Now()
	buf := make([]byte, inputEventSize())
	touching := false
	for {
		if _, err := ioReadFull(file, buf); err != nil {
			if touching && errors.Is(err, os.ErrDeadlineExceeded) {
				a.wakeStandbyByTouch(since)
			}
			return
		}
		switch {
		case !touching && startsTouch(buf):
			if time.Since(armedAt) < settle {
				continue
			}
			touching = true
			if err := file.SetReadDeadline(time.Now().Add(lift)); err != nil {
				a.wakeStandbyByTouch(since)
				return
			}
		case touching && endsTouch(buf):
			a.wakeStandbyByTouch(since)
			return
		}
	}
}

// wakeStandbyByTouch leaves the standby that began at since, if touch wake is
// still enabled. It counts as a toggle for the power button debounce.
func (a *API) wakeStandbyByTouch(since time.Time) {
	if !a.standbySettings().Power.StandbyTouchWake {
		return
	}
	a.standby.mu.Lock()
	current := a.standby.active && a.standby.since.Equal(since)
	if current {
		a.standby.lastToggle = time.Now()
	}
	a.standby.mu.Unlock()
	if current {
		_ = a.exitStandby("touch", since)
	}
}

func (a *API) toggleStandby(reason string) {
	a.standby.mu.Lock()
	now := time.Now()
	if now.Sub(a.standby.lastToggle) < standbyToggleDebounce {
		a.standby.mu.Unlock()
		return
	}
	a.standby.lastToggle = now
	active := a.standby.active
	a.standby.mu.Unlock()
	if active {
		_ = a.ExitStandby(reason)
		// The central audio bus may still be suspended during standby; play
		// only after waking, never while the UI/audio host is frozen.
		if reason == "power button" {
			playHardwarePowerButtonSound(a)
		}
	} else {
		if reason == "power button" {
			playHardwarePowerButtonSound(a)
		}
		_ = a.EnterStandby(reason)
		if minutes := a.standbySettings().Power.StandbyShutdownMinutes; minutes > 0 && a.StandbyActive() {
			a.scheduleIdleShutdown(time.Duration(minutes) * standbyShutdownUnit)
		}
	}
}

// longPressShutdownEnabled: the kernel gpio-poweroff overlay only performs
// the actual power cut *after* Linux has halted. It is not a substitute for
// recognizing a two-second press and scheduling a clean shutdown. MuPiHAT
// therefore uses the same gesture as any other supported power button.
func longPressShutdownEnabled(settings store.BoxSettings) bool {
	return settings.Power.StandbyEnabled && !settings.Power.StandbyLongPressDisabled
}

// Hardware power-button feedback must not be driven by the QML screen-wide
// touch handler: sliders and repeated volume taps are not power presses.
// It uses the configured power/button sound and honors its enable switch.
var playHardwarePowerButtonSound = func(a *API) {
	if err := a.PlayConfiguredSystemSound("button"); err != nil {
		log.Printf("power button sound: %v", err)
	}
}

// handlePowerButton is fed every press (true) and release (false) of the
// power button. logind ignores the key only in standby mode, so without it
// nothing happens here and logind shuts the box down as before.
func (a *API) handlePowerButton(pressed bool) {
	// A press that silences an alarm is used up: it neither blanks the box nor
	// switches it off. The release then finds no started press.
	if pressed && a.stopRingingAlarm() {
		notePowerEvent("press (stopped the alarm)")
		return
	}
	settings := a.standbySettings()
	if !settings.Power.StandbyEnabled {
		if pressed {
			notePowerEvent("press (standby off: logind decides)")
			playHardwarePowerButtonSound(a)
		}
		return
	}
	if pressed {
		notePowerEvent("press")
	} else {
		notePowerEvent("release")
	}
	a.standby.mu.Lock()
	if pressed {
		if a.standby.shutdownPending && !a.standby.shutdownScheduledAt.IsZero() && time.Since(a.standby.shutdownScheduledAt) >= 30*time.Second {
			a.standby.mu.Unlock()
			if !systemdStillRunning() {
				return
			}
			a.standby.mu.Lock()
			// A timer was accepted but the box is still running. Permit retry,
			// not a forced halt; the GPIO path remains kernel-owned.
			if a.standby.shutdownPending && !a.standby.shutdownScheduledAt.IsZero() && time.Since(a.standby.shutdownScheduledAt) >= 30*time.Second {
				a.standby.shutdownPending = false
				a.standby.shutdownScheduledAt = time.Time{}
				a.resetShutdownSoundGuard()
				notePowerEvent("poweroff-not-completed-retry-enabled")
			}
		}
		if a.standby.shutdownPending || !a.standby.pressedAt.IsZero() {
			a.standby.mu.Unlock()
			return // duplicate down event must not retrigger sound or cancel hold
		}
		a.standby.pressGen++
		gen := a.standby.pressGen
		a.standby.pressedAt, a.standby.longFired = time.Now(), false
		a.standby.mu.Unlock()
		if longPressShutdownEnabled(settings) {
			time.AfterFunc(standbyLongPress, func() { a.powerButtonHeld(gen) })
		}
		return
	}
	fired := a.standby.longFired
	held := !a.standby.pressedAt.IsZero()
	if held && !fired && !a.standby.shutdownPending && longPressShutdownEnabled(settings) && time.Since(a.standby.pressedAt) >= standbyLongPress {
		a.standby.longFired, a.standby.shutdownPending = true, true
		a.standby.pressedAt = time.Time{}
		a.standby.pressGen++
		a.standby.mu.Unlock()
		a.shutdownFromPowerButton()
		return
	}
	a.standby.pressedAt = time.Time{}
	a.standby.pressGen++ // cancels a pending long press
	a.standby.mu.Unlock()
	if held && !fired {
		a.toggleStandby("power button")
	}
}

func (a *API) powerButtonHeld(gen uint64) {
	a.standby.mu.Lock()
	if a.standby.pressGen != gen || a.standby.pressedAt.IsZero() || a.standby.longFired || a.standby.shutdownPending {
		a.standby.mu.Unlock()
		return
	}
	a.standby.longFired, a.standby.shutdownPending = true, true
	a.standby.mu.Unlock()
	a.shutdownFromPowerButton()
}

func (a *API) shutdownFromPowerButton() {
	log.Printf("standby: power button held %s, shutting down", standbyLongPress)
	notePowerEvent("long-press-shutdown")
	scheduled := false
	defer func() {
		if !scheduled {
			a.standby.mu.Lock()
			a.standby.shutdownPending = false
			a.standby.shutdownScheduledAt = time.Time{}
			a.standby.mu.Unlock()
		}
	}()
	if a.Connectivity == nil {
		notePowerEvent("poweroff-request-failed agent-unavailable")
		_ = a.ExitStandby("long press")
		return
	}
	// The audio stack is not frozen by standby. Play the recognition cue
	// before USB/Wi-Fi/UI wake work can delay it.
	if err := a.PlayLongPressShutdownSoundOnceBlocking(25 * time.Second); err != nil {
		log.Printf("standby: shutdown sound failed: %v", err)
	}
	_ = a.ExitStandby("long press")
	pin, loaded := powerCutGPIO(deviceTreeRoot)
	notePowerEvent(fmt.Sprintf("poweroff-request gpio-overlay-loaded=%t gpio=%d driver=%s", loaded, pin, powerCutDriverStatus(powerCutDriverRoot)))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, "poweroff", "button"); err != nil {
		a.resetShutdownSoundGuard()
		notePowerEvent("poweroff-request-failed")
		log.Printf("standby: shutdown after long press failed: %v", err)
		return
	}
	a.standby.mu.Lock()
	a.standby.shutdownScheduledAt = time.Now()
	a.standby.mu.Unlock()
	scheduled = true
	notePowerEvent("poweroff-scheduled")
}

// standbyBatteryShutdown shuts a box in standby down without a sound (it is
// asleep, possibly at night).
func (a *API) standbyBatteryShutdown(percent int) error {
	if a.Connectivity == nil {
		return errors.New("system agent unavailable")
	}
	a.shutdownSoundPlayed.Store(true)
	a.systemSoundPlayer().claimShutdown(true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, "poweroff", "standby_battery"); err != nil {
		a.resetShutdownSoundGuard()
		return err
	}
	log.Printf("standby: battery at %d%%, shut down", percent)
	notePowerEvent(fmt.Sprintf("battery-shutdown %d%%", percent))
	return nil
}

// applyPowerKeyMode tells logind whether the backend owns the power button.
func (a *API) applyPowerKeyMode(standby bool) {
	if a.Connectivity == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := a.Connectivity.SetPowerKeyMode(ctx, standby); err != nil {
		log.Printf("standby: power button mode not applied: %v", err)
	}
}

// StartStandbyManager aligns the power button with the settings and reads
// the button for the lifetime of ctx.
func (a *API) StartStandbyManager(ctx context.Context) {
	settings := a.standbySettings()
	a.standby.mu.Lock()
	a.standby.started = true
	a.standby.mu.Unlock()
	notePowerEvent(fmt.Sprintf("backend-started uptime=%ds", uptimeSeconds()))
	go a.applyPowerKeyMode(settings.Power.StandbyEnabled)
	go a.recoverDisplaySignal(ctx)
	go a.syncWaveshare43Touch()
	go func() {
		for ctx.Err() == nil {
			path := ""
			for _, device := range listInputDevices() {
				if device.isPowerButton() {
					path = filepath.Join(devInputDir, device.Event)
					break
				}
			}
			if path == "" {
				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
				}
				continue
			}
			if err := a.readPowerButton(ctx, path); err != nil && ctx.Err() == nil {
				log.Printf("standby: power button %s: %v", path, err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}
	}()
}

func inputEventSize() int {
	// struct input_event: struct timeval, __u16 type, __u16 code, __s32 value
	return int(2*unsafe.Sizeof(uintptr(0))) + 8
}

func (a *API) readPowerButton(ctx context.Context, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { file.Close() })
	defer stop()
	defer file.Close()
	buf := make([]byte, inputEventSize())
	for {
		if _, err := ioReadFull(file, buf); err != nil {
			return err
		}
		if pressed, ok := decodePowerEvent(buf); ok {
			a.handlePowerButton(pressed)
		}
	}
}

// decodePowerEvent reads one struct input_event; ok is false for anything
// but a KEY_POWER press or release (autorepeat included).
func decodePowerEvent(buf []byte) (pressed, ok bool) {
	size := len(buf)
	typ := binary.NativeEndian.Uint16(buf[size-8:])
	code := binary.NativeEndian.Uint16(buf[size-6:])
	value := int32(binary.NativeEndian.Uint32(buf[size-4:]))
	if typ != evKey || code != keyPower || (value != 0 && value != 1) {
		return false, false
	}
	return value == 1, true
}

func ioReadFull(file *os.File, buf []byte) (int, error) {
	read := 0
	for read < len(buf) {
		n, err := file.Read(buf[read:])
		read += n
		if err != nil {
			return read, err
		}
	}
	return read, nil
}

func (a *API) registerStandbyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/standby", func(w http.ResponseWriter, r *http.Request) {
		settings := a.standbySettings()
		a.standby.mu.Lock()
		active, since := a.standby.active, a.standby.since
		a.standby.mu.Unlock()
		// Without a KEY_POWER input device (gpio-shutdown overlay) nothing
		// can toggle standby; the admin page warns about that.
		button := ""
		for _, device := range listInputDevices() {
			if device.isPowerButton() {
				button = device.Name
				break
			}
		}
		_, cut := powerCutGPIO(deviceTreeRoot)
		out := map[string]any{"enabled": settings.Power.StandbyEnabled, "active": active, "power_button": button, "hardware_power_off": cut}
		if active {
			out["since"] = since
		}
		jsonResponse(w, http.StatusOK, out)
	})
	// Local only: tests on the box, and later Home Assistant/app wake.
	mux.HandleFunc("POST /api/internal/standby", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("standby control is local-only"))
			return
		}
		var input struct {
			Active bool `json:"active"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		var err error
		if input.Active {
			err = a.EnterStandby("local request")
		} else {
			err = a.ExitStandby("local request")
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"active": a.StandbyActive()})
	})
}
