// Package gpio abstracts reading hardware button GPIO lines behind a small
// interface (Backend/Line) so the rest of MuPiBox-NG never depends on the
// Linux gpiochip ioctl details directly. Reading is strictly event-driven
// (a blocking read on a kernel-provided fd, never a polling loop) -- see
// chardev_linux.go for the real /dev/gpiochipN transport and gpio.go's
// SimulatedBackend for fully hardware-free unit testing.
package gpio

import (
	"errors"
	"sync"
	"time"
)

// PullMode mirrors store.GPIOButtonPin.PullMode; kept as its own type here
// so this package has no dependency on internal/store (server.go is the
// only place that translates between the two).
type PullMode string

const (
	PullUp   PullMode = "up"
	PullDown PullMode = "down"
	PullNone PullMode = "none"
)

// Edge is one observed transition on a Line, already resolved for
// ActiveLow (Pressed==true always means "the button is now physically
// pressed", regardless of wiring polarity).
type Edge struct {
	Pressed bool
	At      time.Time
}

// Line is one open, event-producing GPIO input line. Close must release
// the underlying fd/handle exactly once and must be safe to call more than
// once; after Close, Edges() must be (or become) closed rather than block
// forever.
type Line interface {
	Edges() <-chan Edge
	Close() error
}

// Backend opens one GPIO input line by chip path and offset (BCM GPIO
// number on every Pi model MuPiBox-NG targets, see docs "Pins NICHT fest
// verdrahten"). Implementations must configure the requested pull
// resistor and request BOTH edges from the kernel; ActiveLow inversion is
// the backend's responsibility so callers only ever see logical
// press/release in Edge.Pressed.
type Backend interface {
	OpenInputLine(chipPath string, offset int, pull PullMode, activeLow bool) (Line, error)
}

// ButtonAction is the shared, hardware-independent vocabulary a configured
// GPIO line maps to (see store.ButtonSettings' fields). It intentionally
// reuses the same names as server.TransportCommand conceptually, but is
// declared independently so this package has no dependency on
// internal/server -- the server layer maps one to the other when wiring
// ButtonManager (see internal/server/gpio.go).
type ButtonAction string

const (
	ActionPlayPause    ButtonAction = "play_pause"
	ActionPrevious     ButtonAction = "previous"
	ActionNext         ButtonAction = "next"
	ActionVolumeUp     ButtonAction = "volume_up"
	ActionVolumeDown   ButtonAction = "volume_down"
	ActionOutputSwitch ButtonAction = "output_switch"
)

// ButtonConfig is one configured line for the ButtonManager.
type ButtonConfig struct {
	Action     ButtonAction
	ChipPath   string
	Offset     int
	Pull       PullMode
	ActiveLow  bool
	DebounceMS int
}

// volumeRepeatActions are the only actions that repeat while held -- see
// docs "Volume-Taste darf bei Halten sinnvoll wiederholen". Every other
// action fires exactly once per physical press, no gesture recognition.
var volumeRepeatActions = map[ButtonAction]bool{ActionVolumeUp: true, ActionVolumeDown: true}

const (
	longPressRepeatDelay    = 500 * time.Millisecond
	longPressRepeatInterval = 250 * time.Millisecond
)

// ButtonManager opens one Line per configured button and invokes onPress
// for each debounced, logical button press. Volume actions additionally
// repeat onPress at longPressRepeatInterval while physically held past
// longPressRepeatDelay -- no other gesture recognition (long-press-as-a-
// different-action, double-tap, etc.) is implemented, matching Phase 6's
// "keine unnötige komplexe Gestenerkennung".
type ButtonManager struct {
	onPress func(ButtonAction)

	mu    sync.Mutex
	lines []Line
	wg    sync.WaitGroup
	stop  chan struct{}
}

// NewButtonManager opens every configured button's Line via backend and
// starts watching it in the background. If any Line fails to open, every
// already-opened Line is closed before returning the error -- a partial
// button setup is never left running silently.
func NewButtonManager(backend Backend, configs []ButtonConfig, onPress func(ButtonAction)) (*ButtonManager, error) {
	if backend == nil {
		return nil, errors.New("gpio backend is required")
	}
	if onPress == nil {
		onPress = func(ButtonAction) {}
	}
	m := &ButtonManager{onPress: onPress, stop: make(chan struct{})}
	for _, cfg := range configs {
		line, err := backend.OpenInputLine(cfg.ChipPath, cfg.Offset, cfg.Pull, cfg.ActiveLow)
		if err != nil {
			m.Close()
			return nil, err
		}
		m.lines = append(m.lines, line)
		m.wg.Add(1)
		go m.watch(cfg, line)
	}
	return m, nil
}

// pressedReader is implemented by real GPIO lines. A current-state check
// prevents runaway repeat even when a release edge is lost or delayed.
type pressedReader interface {
	Pressed() (bool, error)
}

func (m *ButtonManager) watch(cfg ButtonConfig, line Line) {
	defer m.wg.Done()
	debounce := time.Duration(cfg.DebounceMS) * time.Millisecond
	var lastAccepted time.Time
	var repeatTimer *time.Timer
	var repeatC <-chan time.Time
	held := false

	stopRepeat := func() {
		held = false
		repeatC = nil
		if repeatTimer != nil {
			if !repeatTimer.Stop() {
				select {
				case <-repeatTimer.C:
				default:
				}
			}
			repeatTimer = nil
		}
	}
	scheduleRepeat := func(after time.Duration) {
		if repeatTimer == nil {
			repeatTimer = time.NewTimer(after)
		} else {
			repeatTimer.Reset(after)
		}
		repeatC = repeatTimer.C
	}
	defer stopRepeat()

	for {
		select {
		case <-m.stop:
			return
		case edge, ok := <-line.Edges():
			if !ok {
				return
			}
			if !edge.Pressed {
				// A release must cancel the *entire* long-press lifecycle.
				// The old self-rescheduling time.AfterFunc implementation
				// could leave an already-fired callback chain alive forever,
				// causing phantom volume changes after the key was released.
				stopRepeat()
				continue
			}
			if debounce > 0 && edge.At.Sub(lastAccepted) < debounce {
				continue
			}
			lastAccepted = edge.At
			held = true
			m.onPress(cfg.Action)
			if volumeRepeatActions[cfg.Action] {
				scheduleRepeat(longPressRepeatDelay)
			}
		case <-repeatC:
			repeatC = nil
			if !held || !volumeRepeatActions[cfg.Action] {
				continue
			}
			// Fail closed if the line is released or its state cannot be read.
			if reader, ok := line.(pressedReader); ok {
				pressed, err := reader.Pressed()
				if err != nil || !pressed {
					stopRepeat()
					continue
				}
			}
			m.onPress(cfg.Action)
			scheduleRepeat(longPressRepeatInterval)
		}
	}
}

// Close stops watching every line and releases them. Safe to call more
// than once; subsequent calls are a no-op. Waits for all watcher
// goroutines to exit, so no goroutine/device leak survives a Close call.
func (m *ButtonManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case <-m.stop:
		return nil // already closed
	default:
		close(m.stop)
	}
	var firstErr error
	for _, line := range m.lines {
		if err := line.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	m.wg.Wait()
	return firstErr
}
