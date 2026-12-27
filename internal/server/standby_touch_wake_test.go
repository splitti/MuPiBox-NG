package server

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mupibox/internal/store"
)

func touchEvent(typ, code uint16, value int32) []byte {
	buf := make([]byte, inputEventSize())
	size := len(buf)
	binary.NativeEndian.PutUint16(buf[size-8:], typ)
	binary.NativeEndian.PutUint16(buf[size-6:], code)
	binary.NativeEndian.PutUint32(buf[size-4:], uint32(value))
	return buf
}

// touchWakeAPI is standbyTestAPI with a grabbed touchscreen that delivers
// events written to the returned pipe.
func touchWakeAPI(t *testing.T, touchWake bool) (*API, *fakeTouchGrab, func() *os.File) {
	t.Helper()
	api, grab := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Power.StandbyTouchWake = touchWake
	})
	standbyLongPress = 5 * time.Second
	oldSettle, oldLift := standbyTouchWakeSettle, standbyTouchWakeLift
	standbyTouchWakeSettle, standbyTouchWakeLift = 0, time.Second
	t.Cleanup(func() { standbyTouchWakeSettle, standbyTouchWakeLift = oldSettle, oldLift })
	// Runs first: ends a standby the test left active and its reader.
	t.Cleanup(func() { _ = api.ExitStandby("test end") })
	writers := make(chan *os.File, 4)
	grabInput = func(path string) (*os.File, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { w.Close() })
		grab.mu.Lock()
		grab.grabbed[filepath.Base(path)] = true
		grab.mu.Unlock()
		writers <- w
		return r, nil
	}
	next := func() *os.File {
		select {
		case w := <-writers:
			return w
		case <-time.After(time.Second):
			t.Fatal("touchscreen was not grabbed")
			return nil
		}
	}
	return api, grab, next
}

func writeEvents(t *testing.T, w *os.File, events ...[]byte) {
	t.Helper()
	// One write: an early event may already wake the box, which closes the pipe.
	var all []byte
	for _, event := range events {
		all = append(all, event...)
	}
	if _, err := w.Write(all); err != nil {
		t.Fatal(err)
	}
}

func waitStandby(api *API, active bool, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if api.StandbyActive() == active {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return api.StandbyActive() == active
}

func TestStandbyTouchWakeIsOffByDefault(t *testing.T) {
	if store.NormalizeBoxSettings(store.BoxSettings{}).Power.StandbyTouchWake {
		t.Fatal("touch wake must default to off")
	}
	api, _, next := touchWakeAPI(t, false)
	if err := api.EnterStandby("power button"); err != nil || !api.StandbyActive() {
		t.Fatalf("enter: %v", err)
	}
	w := next()
	writeEvents(t, w, touchEvent(evKey, btnTouch, 1), touchEvent(evKey, btnTouch, 0))
	if waitStandby(api, false, 150*time.Millisecond) {
		t.Fatal("a tap woke the box although touch wake is off")
	}
}

func TestStandbyTouchWakeWakesWhenTheFingerLifts(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	if err := api.EnterStandby("idle"); err != nil || !api.StandbyActive() {
		t.Fatalf("enter: %v", err)
	}
	w := next()
	writeEvents(t, w, touchEvent(evAbs, absMTTrackingID, 7), touchEvent(evKey, btnTouch, 1))
	if waitStandby(api, false, 100*time.Millisecond) {
		t.Fatal("the box woke before the finger lifted; the UI would receive the rest of the tap")
	}
	writeEvents(t, w, touchEvent(evAbs, absMTTrackingID, -1), touchEvent(evKey, btnTouch, 0))
	if !waitStandby(api, false, time.Second) {
		t.Fatal("lifting the finger did not wake the box")
	}
	// The grabbed device itself must be closed on wake. A shared release
	// counter could also count devices of other tests' background work.
	if _, err := w.Write(touchEvent(evKey, btnTouch, 1)); !errors.Is(err, syscall.EPIPE) {
		t.Fatalf("touch must be released on wake, write after wake: %v", err)
	}
}

func TestStandbyTouchWakeIgnoresAFingerAlreadyOnTheGlass(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	w := next()
	// Movement and lift of a contact that began before standby.
	writeEvents(t, w, touchEvent(evAbs, 0x35, 100), touchEvent(evAbs, absMTTrackingID, -1), touchEvent(evKey, btnTouch, 0))
	if waitStandby(api, false, 150*time.Millisecond) {
		t.Fatal("a touch that began before standby woke the box")
	}
}

func TestStandbyTouchWakeIgnoresTouchesWhileSettling(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	standbyTouchWakeSettle = 300 * time.Millisecond
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	w := next()
	writeEvents(t, w, touchEvent(evKey, btnTouch, 1), touchEvent(evKey, btnTouch, 0))
	if waitStandby(api, false, 150*time.Millisecond) {
		t.Fatal("a touch right after entering standby woke the box")
	}
	time.Sleep(200 * time.Millisecond)
	writeEvents(t, w, touchEvent(evKey, btnTouch, 1), touchEvent(evKey, btnTouch, 0))
	if !waitStandby(api, false, time.Second) {
		t.Fatal("a tap after the settle time did not wake the box")
	}
}

func TestStandbyTouchWakeWakesAfterTheLiftTimeout(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	standbyTouchWakeLift = 80 * time.Millisecond
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	w := next()
	writeEvents(t, w, touchEvent(evKey, btnTouch, 1))
	if !waitStandby(api, false, time.Second) {
		t.Fatal("a finger left on the glass must still wake the box after the lift timeout")
	}
}

func TestStandbyTouchWakeKeepsThePowerButton(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if !api.StandbyActive() {
		t.Fatal("short press must still enter standby")
	}
	_ = next()
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if api.StandbyActive() {
		t.Fatal("short press must still wake the box")
	}
}

func TestStandbyTouchWakeDoesNotEndANewerStandby(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	_ = next()
	api.standby.mu.Lock()
	old := api.standby.since
	api.standby.mu.Unlock()
	if err := api.ExitStandby("power button"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	_ = next()
	api.wakeStandbyByTouch(old)
	if !api.StandbyActive() {
		t.Fatal("a touch from an earlier standby ended the current one")
	}
}

func TestStandbyTouchWakeRespectsALaterDisable(t *testing.T) {
	api, _, next := touchWakeAPI(t, true)
	if err := api.EnterStandby("power button"); err != nil {
		t.Fatal(err)
	}
	w := next()
	settings, err := api.currentSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Power.StandbyTouchWake = false
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	writeEvents(t, w, touchEvent(evKey, btnTouch, 1), touchEvent(evKey, btnTouch, 0))
	if waitStandby(api, false, 150*time.Millisecond) {
		t.Fatal("touch woke the box after touch wake was turned off")
	}
}
