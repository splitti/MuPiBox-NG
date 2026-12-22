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
	mu       sync.Mutex
	settle   time.Duration       // test hook for displaySignalSettle
	sleep    func(time.Duration) // test hook for the settle wait (time.Sleep)
	off      bool
	done     bool               // the agent switched the signal off for offGen and nothing woke it yet
	settling uint64             // generation of a switch-off still in its settle wait
	waking   bool               // do not race concurrent touch/button wake attempts
	gen      uint64             // bumped by every "on", wake and standby: a pending switch-off gives up
	offGen   uint64             // generation owning the outstanding off request
	stop     context.CancelFunc // ends the touch watch
}

func signalOffWanted(settings store.BoxSettings) bool {
	return !settings.Display.KeepSignalWhenOff
}

// switchDisplaySignalOff switches the signal off and waits until it is done.
func (a *API) switchDisplaySignalOff(playing bool) {
	if finish := a.beginDisplaySignalOff(playing); finish != nil {
		finish()
	}
}

// beginDisplaySignalOff runs when the UI switched the backlight off. It takes
// the off reservation before the request is answered, so that an "on" right
// after it always finds and cancels it, however late the background work
// starts. It returns that work (settle, agent call), or nil if there is
// nothing to do.
func (a *API) beginDisplaySignalOff(playing bool) func() {
	settings := a.standbySettings()
	if a.Connectivity == nil || !signalOffWanted(settings) || a.StandbyActive() {
		return nil
	}
	s := &a.displaySignal
	s.mu.Lock()
	// An "on" cancelled the switch-off that is still waiting: this one takes
	// its place, so that a quick Off -> On -> Off still ends with the signal
	// off. The cancelled one notices that it lost its reservation. Never
	// while a wake is running: its success clears the reservation.
	cancelled := !s.waking && s.settling != 0 && s.settling == s.offGen && s.gen != s.offGen
	if s.off && !cancelled {
		s.mu.Unlock()
		return nil
	}
	s.off = true
	s.gen++
	gen := s.gen
	s.offGen, s.settling = gen, gen
	offAt := time.Now()
	activity := a.uiActivityGeneration.Load()
	ctx, cancel := context.WithCancel(a.backgroundContext())
	s.stop = cancel
	settle, sleep := s.settle, s.sleep
	s.mu.Unlock()
	p := pendingSignalOff{gen: gen, ctx: ctx, cancel: cancel, settle: settle, sleep: sleep,
		settings: settings, offAt: offAt, activity: activity, playing: playing}
	return func() { a.finishDisplaySignalOff(p) }
}

// pendingSignalOff is a switch-off that holds its reservation.
type pendingSignalOff struct {
	gen      uint64
	ctx      context.Context
	cancel   context.CancelFunc
	settle   time.Duration
	sleep    func(time.Duration)
	settings store.BoxSettings
	offAt    time.Time
	activity uint64
	playing  bool
}

// finishDisplaySignalOff waits until the UI has its answer, then lets the
// agent stop the UI and power the output down, unless the display was
// switched on again, woken or handed to standby meanwhile.
func (a *API) finishDisplaySignalOff(p pendingSignalOff) {
	s := &a.displaySignal
	gen, ctx, cancel, settle, sleep := p.gen, p.ctx, p.cancel, p.settle, p.sleep
	settings, offAt, activity, playing := p.settings, p.offAt, p.activity, p.playing
	if settle <= 0 {
		settle = displaySignalSettle
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	sleep(settle)
	s.mu.Lock()
	if s.settling == gen {
		s.settling = 0
	}
	current := s.gen == gen
	s.mu.Unlock()
	if !current {
		// A quick Display-Off -> On transition must not leave the
		// unconfirmed "off" reservation behind. Otherwise every later
		// attempt to turn off the display returns without doing anything.
		s.mu.Lock()
		if s.offGen == gen {
			s.off, s.done, s.stop = false, false, nil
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
			s.off, s.done, s.stop = false, false, nil
		}
		s.mu.Unlock()
		cancel()
		return
	}
	s.mu.Lock()
	woken := s.gen != gen
	if !woken {
		// From here on keepDisplaySignal can no longer stop this switch-off
		// through the generation; it wakes the display instead.
		s.done = true
	}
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
			s.mu.Lock()
			if s.offGen == gen {
				s.done = true // a later "display on" retries the wake
			}
			s.mu.Unlock()
			uiStopped.Store(true)
			return
		}
		s.mu.Lock()
		if s.offGen == gen {
			s.off, s.done, s.stop = false, false, nil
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

// wakeDisplaySignal brings signal and UI back after a switch-off.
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
	s.off, s.done = false, false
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
	s.off, s.done, s.stop = false, false, nil
	s.gen++
}

// keepDisplaySignal: the UI switched the display on again. A switch-off still
// waiting or talking to the agent gives up or switches the signal on again
// itself. It returns true if the switch-off had already finished, so that the
// caller wakes the display: otherwise an "on" that reaches the backend just
// after the switch-off was lost and the display stayed dark.
func (a *API) keepDisplaySignal() bool {
	s := &a.displaySignal
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	return s.off && s.done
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
