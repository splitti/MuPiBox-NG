package server

import (
	"context"
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"mupibox/internal/store"
)

// Display signal off for "display off".
//
// Some panels (Waveshare DSI 4.3" and 5") stay lit at backlight 0 and only go
// dark once the display signal stops, which needs the UI stopped (see the
// system agent's setDisplaySignal). When the UI switches the display off, the
// box therefore stops the UI and powers the output down; a touch on the
// screen, a button, an RFID card or other activity (noteUIActivity) brings the
// signal and the UI back (about 1.7 s on a Pi 4). Standby does the same on the
// agent side. Display.KeepSignalWhenOff keeps the old behaviour.

// displaySignalSettle lets the UI receive the answer to its "display off"
// request before it is stopped.
const displaySignalSettle = 300 * time.Millisecond

type displaySignalState struct {
	mu     sync.Mutex
	settle time.Duration // test hook for displaySignalSettle
	off    bool
	waking bool               // do not race concurrent touch/button wake attempts
	gen    uint64             // bumped by every "on", wake and standby: a pending switch-off gives up
	offGen uint64             // generation owning the outstanding off request
	stop   context.CancelFunc // ends the touch watch
}

func signalOffWanted(settings store.BoxSettings) bool {
	return !settings.Display.KeepSignalWhenOff
}

// switchDisplaySignalOff runs after the UI switched the backlight off.
func (a *API) switchDisplaySignalOff(playing bool) {
	settings := a.standbySettings()
	if a.Connectivity == nil || !signalOffWanted(settings) || a.StandbyActive() {
		return
	}
	s := &a.displaySignal
	s.mu.Lock()
	if s.off {
		s.mu.Unlock()
		return
	}
	s.off = true
	s.gen++
	gen := s.gen
	s.offGen = gen
	offAt := time.Now()
	activity := a.uiActivityGeneration.Load()
	ctx, cancel := context.WithCancel(a.backgroundContext())
	s.stop = cancel
	settle := s.settle
	s.mu.Unlock()
	if settle <= 0 {
		settle = displaySignalSettle
	}
	time.Sleep(settle)
	s.mu.Lock()
	current := s.gen == gen
	s.mu.Unlock()
	if !current {
		// A quick Display-Off -> On transition must not leave the
		// unconfirmed "off" reservation behind. Otherwise every later
		// attempt to turn off the display returns without doing anything.
		s.mu.Lock()
		if s.offGen == gen {
			s.off, s.stop = false, nil
		}
		s.mu.Unlock()
		cancel()
		return // switched on again, woken or standby meanwhile
	}
	// Stopping the UI takes about two seconds in which it no longer reacts.
	// Watch the touchscreen before that starts, so no tap gets lost.
	var uiStopped atomic.Bool
	a.watchDisplayWakeTouches(ctx, &uiStopped)
	callCtx, callCancel := context.WithTimeout(context.Background(), 25*time.Second)
	err := a.Connectivity.SetDisplaySignal(callCtx, false)
	callCancel()
	if err != nil {
		log.Printf("display: switching the signal off failed, keeping the UI: %v", err)
		s.mu.Lock()
		if s.offGen == gen {
			s.off, s.stop = false, nil
		}
		s.mu.Unlock()
		cancel()
		return
	}
	s.mu.Lock()
	woken := s.gen != gen
	s.mu.Unlock()
	if woken {
		// The agent may have stopped Qt after the first wake. Restore it
		// again and clear the off reservation only after an acknowledged
		// restart. On failure keep the watcher available for another wake.
		callCtx, callCancel := context.WithTimeout(context.Background(), 25*time.Second)
		err := a.Connectivity.SetDisplaySignal(callCtx, true)
		callCancel()
		if err != nil {
			log.Printf("display: signal on after an early wake failed: %v", err)
			uiStopped.Store(true)
			return
		}
		s.mu.Lock()
		if s.offGen == gen {
			s.off, s.stop = false, nil
		}
		s.mu.Unlock()
		cancel()
		return
	}
	log.Printf("display: signal off")
	uiStopped.Store(true)
	// Qt was stopped by the agent. Hand off the remaining idle power
	// stages to the backend for as long as this off generation is current.
	if idleStageConfigured(settings.Display.IdleStopped, "standby") ||
		idleStageConfigured(settings.Display.IdleStopped, "shutdown") {
		a.runBackground(func(context.Context) {
			a.watchIdleAfterDisplayOff(ctx, gen, activity, offAt, playing, settings.Display)
		})
	}
}

// watchDisplayWakeTouches uses existing evdev events and does not poll.
// Until uiStopped is set, only a new touch counts: the finger that switched
// the display off may still be on the glass.
func (a *API) watchDisplayWakeTouches(ctx context.Context, uiStopped *atomic.Bool) {
	for _, device := range listInputDevices() {
		if device.isTouchscreen() {
			go a.watchTouchForWake(ctx, filepath.Join(devInputDir, device.Event), uiStopped)
		}
	}
}

// wakeDisplaySignal brings signal and UI back after switchDisplaySignalOff.
func (a *API) wakeDisplaySignal(reason string) {
	s := &a.displaySignal
	s.mu.Lock()
	if !s.off || s.waking {
		s.mu.Unlock()
		return
	}
	s.waking = true
	s.gen++ // a pending switch-off must notice the wake
	s.mu.Unlock()
	if a.Connectivity == nil {
		s.mu.Lock()
		s.waking = false
		s.mu.Unlock()
		return
	}
	settings := a.standbySettings()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := a.Connectivity.SetDisplaySignal(ctx, true); err != nil {
		// Keep "off" and the touch watcher so another touch/button can
		// retry. Previously the flag and watcher were dropped BEFORE the
		// agent had actually restarted Qt, leaving the box unresponsive.
		s.mu.Lock()
		s.waking = false
		s.mu.Unlock()
		log.Printf("display: switching the signal on failed (wake retry possible): %v", err)
		return
	}
	s.mu.Lock()
	s.waking = false
	s.off = false
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	s.mu.Unlock()
	brightness, _ := store.EffectiveDisplayBrightnessAt(settings.Display, time.Now())
	if _, err := a.Connectivity.SetDisplayBacklight(ctx, "on", brightness); err != nil {
		log.Printf("display: backlight on after the signal failed: %v", err)
	}
	log.Printf("display: signal on (%s)", reason)
}

// recoverDisplaySignal runs at start: a UI the agent stopped for the signal
// before this backend started (restart, update) would otherwise stay off,
// since nothing here remembers it. The agent starts it only then.
func (a *API) recoverDisplaySignal(ctx context.Context) {
	if a.Connectivity == nil {
		return
	}
	for attempt := 0; attempt < 10; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		err := a.Connectivity.SetDisplaySignal(callCtx, true)
		cancel()
		if err == nil || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second): // the agent may still be starting
		}
	}
}

// displaySignalOff reports whether the signal is off for "display off".
func (a *API) displaySignalOff() bool {
	a.displaySignal.mu.Lock()
	defer a.displaySignal.mu.Unlock()
	return a.displaySignal.off
}

// dropDisplaySignalState hands an off signal over to standby, whose exit
// starts the UI again.
func (a *API) dropDisplaySignalState() {
	s := &a.displaySignal
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.stop()
	}
	s.off, s.stop = false, nil
	s.gen++
}

// keepDisplaySignal: the UI switched the display on again; a switch-off still
// waiting gives up.
func (a *API) keepDisplaySignal() {
	a.displaySignal.mu.Lock()
	a.displaySignal.gen++
	a.displaySignal.mu.Unlock()
}

const (
	evAbs             = 3
	btnTouch          = 0x14a
	absMTTrackingID   = 0x39
	touchRetryBackoff = 300 * time.Millisecond
)

// startsTouch reports whether one struct input_event begins a new touch:
// BTN_TOUCH pressed, or a new multitouch contact.
func startsTouch(buf []byte) bool {
	size := len(buf)
	typ := binary.NativeEndian.Uint16(buf[size-8:])
	code := binary.NativeEndian.Uint16(buf[size-6:])
	value := int32(binary.NativeEndian.Uint32(buf[size-4:]))
	return typ == evKey && code == btnTouch && value == 1 || typ == evAbs && code == absMTTrackingID && value >= 0
}

// endsTouch reports whether one struct input_event ends a touch: BTN_TOUCH
// released, or a multitouch contact lifted.
func endsTouch(buf []byte) bool {
	size := len(buf)
	typ := binary.NativeEndian.Uint16(buf[size-8:])
	code := binary.NativeEndian.Uint16(buf[size-6:])
	value := int32(binary.NativeEndian.Uint32(buf[size-4:]))
	return typ == evKey && code == btnTouch && value == 0 || typ == evAbs && code == absMTTrackingID && value < 0
}

// watchTouchForWake wakes the display on the first event of a touchscreen
// while the UI is stopped (nothing else reads it then), and on a new touch
// while the UI is being stopped.
func (a *API) watchTouchForWake(ctx context.Context, path string, uiStopped *atomic.Bool) {
	file, err := os.Open(path)
	if err != nil {
		log.Printf("display: touch %s not watched for wake: %v", path, err)
		return
	}
	stop := context.AfterFunc(ctx, func() { file.Close() })
	defer stop()
	defer file.Close()
	buf := make([]byte, inputEventSize())
	for {
		if _, err := ioReadFull(file, buf); err != nil {
			return
		}
		if !uiStopped.Load() && !startsTouch(buf) {
			continue
		}
		a.wakeDisplaySignal("touch")
		// Retry on a fresh touch if the agent could not start the UI.
		// No timer/polling while waiting for input; only pace failure
		// retries so a stream of touch events cannot flood the agent.
		select {
		case <-ctx.Done():
			return
		case <-time.After(touchRetryBackoff):
		}
	}
}
