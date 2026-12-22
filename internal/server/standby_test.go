package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

// Representative synthetic input-device fixture for a Pi 4 with a MuPiHAT and DSI touchscreen.
const box85InputDevices = `I: Bus=0019 Vendor=0001 Product=0001 Version=0100
N: Name="soc:shutdown_button@11"
P: Phys=gpio-keys/input0
H: Handlers=kbd event0
B: PROP=0
B: EV=3
B: KEY=10000000000000 0

I: Bus=001e Vendor=0000 Product=0000 Version=0001
N: Name="vc4-hdmi-0"
H: Handlers=kbd event1
B: PROP=20
B: EV=100017
B: KEY=ffffc000000000 3ff 0 400000320fc200 40830c900000000 0 210300 49d2c040ec00 1e378000000000 8010000010000000

I: Bus=0018 Vendor=0000 Product=0000 Version=0000
N: Name="10-0038 generic ft5x06 (79)"
H: Handlers=mouse0 event3
B: PROP=2
B: EV=b
B: KEY=400 0 0 0 0 0
B: ABS=260800000000003
`

func TestInputDevicesFindPowerButtonAndTouchscreen(t *testing.T) {
	devices := parseInputDevices(box85InputDevices)
	if len(devices) != 3 {
		t.Fatalf("parsed %d devices", len(devices))
	}
	var power, touch []string
	for _, device := range devices {
		if device.isPowerButton() {
			power = append(power, device.Event)
		}
		if device.isTouchscreen() {
			touch = append(touch, device.Event)
		}
	}
	if len(power) != 1 || power[0] != "event0" {
		t.Fatalf("power buttons %v; HDMI CEC must not count", power)
	}
	if len(touch) != 1 || touch[0] != "event3" {
		t.Fatalf("touchscreens %v", touch)
	}
}

func powerEvent(code uint16, value int32) []byte {
	buf := make([]byte, inputEventSize())
	size := len(buf)
	binary.NativeEndian.PutUint16(buf[size-8:], evKey)
	binary.NativeEndian.PutUint16(buf[size-6:], code)
	binary.NativeEndian.PutUint32(buf[size-4:], uint32(value))
	return buf
}

func TestDecodePowerEvent(t *testing.T) {
	if pressed, ok := decodePowerEvent(powerEvent(keyPower, 1)); !ok || !pressed {
		t.Fatal("press not decoded")
	}
	if pressed, ok := decodePowerEvent(powerEvent(keyPower, 0)); !ok || pressed {
		t.Fatal("release not decoded")
	}
	if _, ok := decodePowerEvent(powerEvent(keyPower, 2)); ok {
		t.Fatal("autorepeat must be ignored")
	}
	if _, ok := decodePowerEvent(powerEvent(115, 1)); ok {
		t.Fatal("other keys must be ignored")
	}
}

type fakeTouchGrab struct {
	mu       sync.Mutex
	grabbed  map[string]bool
	released int
}

func standbyTestAPI(t *testing.T, mutate func(*store.BoxSettings)) (*API, *fakeTouchGrab) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings, err := (&API{}).currentSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings = store.NormalizeBoxSettings(settings)
	settings.Power.StandbyEnabled = true
	settings.Power.StandbyLEDPercent = 7
	if mutate != nil {
		mutate(&settings)
	}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	devices := filepath.Join(dir, "devices")
	if err := os.WriteFile(devices, []byte(box85InputDevices), 0o644); err != nil {
		t.Fatal(err)
	}
	grab := &fakeTouchGrab{grabbed: map[string]bool{}}
	oldFile, oldDir, oldGrab, oldRelease := inputDevicesFile, devInputDir, grabInput, releaseInput
	oldLong, oldDebounce, oldBlack := standbyLongPress, standbyToggleDebounce, standbyUIBlackWait
	standbyUIBlackWait = 0
	oldDT, oldLog := deviceTreeRoot, powerEventLogPath
	deviceTreeRoot, powerEventLogPath = filepath.Join(dir, "device-tree"), filepath.Join(dir, "power-button.log")
	inputDevicesFile, devInputDir = devices, dir
	standbyLongPress, standbyToggleDebounce = 60*time.Millisecond, 0
	grabInput = func(path string) (*os.File, error) {
		grab.mu.Lock()
		defer grab.mu.Unlock()
		grab.grabbed[filepath.Base(path)] = true
		return os.Open(devices)
	}
	releaseInput = func(file *os.File) {
		grab.mu.Lock()
		grab.released++
		grab.mu.Unlock()
		file.Close()
	}
	t.Cleanup(func() {
		inputDevicesFile, devInputDir, grabInput, releaseInput = oldFile, oldDir, oldGrab, oldRelease
		standbyLongPress, standbyToggleDebounce, standbyUIBlackWait = oldLong, oldDebounce, oldBlack
		deviceTreeRoot, powerEventLogPath = oldDT, oldLog
	})
	return &API{Store: db}, grab
}

func TestShortPressTogglesStandbyAndDisablesTouch(t *testing.T) {
	api, grab := standbyTestAPI(t, nil)
	// Short presses only. Each press and release syncs the power event log to
	// disk; on a slow disk that alone can exceed the 60 ms test threshold and
	// turn the press into a long press. standbyTestAPI restores the value.
	standbyLongPress = 5 * time.Second
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if !api.StandbyActive() {
		t.Fatal("short press did not enter standby")
	}
	if !grab.grabbed["event3"] || grab.grabbed["event0"] || len(grab.grabbed) != 1 {
		t.Fatalf("grabbed %v, want only the touchscreen", grab.grabbed)
	}
	if !api.uiStateResponse().Standby {
		t.Fatal("the UI must cover the screen in black: displays without a backlight device stay lit")
	}
	generation := api.uiActivityGeneration.Load()
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if api.StandbyActive() {
		t.Fatal("second short press did not wake the box")
	}
	if grab.released != 1 {
		t.Fatalf("touch released %d times", grab.released)
	}
	if api.uiActivityGeneration.Load() == generation {
		t.Fatal("waking must tell the UI to wake its display")
	}
	if api.uiStateResponse().Standby {
		t.Fatal("the black overlay must be lifted on wake")
	}
}

// The configured hardware sound belongs to the real key event, never a
// screen-wide QML TapHandler, which also receives seek/volume gestures.
func TestPhysicalPowerButtonSoundIsNotDuplicated(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	// This test checks duplicate short presses, not long-press shutdown.
	// The shared 60 ms test threshold can expire under slow CI scheduling
	// between DOWN and UP and turn a short press into a long press.
	standbyLongPress = 5 * time.Second
	sounds := 0
	old := playHardwarePowerButtonSound
	playHardwarePowerButtonSound = func(a *API) {
		if a != api {
			t.Fatal("sound called on the wrong API")
		}
		sounds++
	}
	t.Cleanup(func() { playHardwarePowerButtonSound = old })

	api.handlePowerButton(true)
	api.handlePowerButton(true) // duplicate DOWN must not play again
	if sounds != 0 {
		t.Fatalf("key down must be silent until the gesture is known, sounds=%d", sounds)
	}
	api.handlePowerButton(false)
	if sounds != 1 || !api.StandbyActive() {
		t.Fatalf("standby entry sounds=%d active=%v; expected one sound", sounds, api.StandbyActive())
	}
	api.handlePowerButton(true) // audio host is still sleeping
	if sounds != 1 {
		t.Fatalf("key down in standby played sound before wake: %d", sounds)
	}
	api.handlePowerButton(false)
	if sounds != 2 || api.StandbyActive() {
		t.Fatalf("waking sounds=%d active=%v; expected exactly two sounds", sounds, api.StandbyActive())
	}
}

func TestPowerButtonSoundWithStandbyDisabled(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) { s.Power.StandbyEnabled = false })
	count := 0
	old := playHardwarePowerButtonSound
	playHardwarePowerButtonSound = func(*API) { count++ }
	t.Cleanup(func() { playHardwarePowerButtonSound = old })

	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if count != 1 || api.StandbyActive() {
		t.Fatalf("logind-mode press sound count=%d, standby=%v", count, api.StandbyActive())
	}
}

func TestPowerButtonIgnoredWithoutStandbyMode(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) { s.Power.StandbyEnabled = false })
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if api.StandbyActive() {
		t.Fatal("logind owns the button without standby mode")
	}
}

func TestLongPressShutsDownInsteadOfToggling(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	api.handlePowerButton(true)
	time.Sleep(3 * standbyLongPress)
	api.standby.mu.Lock()
	fired := api.standby.longFired
	api.standby.mu.Unlock()
	if !fired {
		t.Fatal("holding the button did not trigger the shutdown")
	}
	api.handlePowerButton(false)
	if api.StandbyActive() {
		t.Fatal("releasing after a long press must not enter standby")
	}
}

func TestLongPressAlsoShutsDownWithMuPiHATAndPowerCut(t *testing.T) {
	for _, variant := range []struct {
		name     string
		mutate   func(*store.BoxSettings)
		powerCut bool
	}{
		{name: "mupihat", mutate: func(s *store.BoxSettings) { s.MuPiHAT.Enabled = true }},
		{name: "power-cut-overlay", powerCut: true},
		{name: "mupihat-with-power-cut", mutate: func(s *store.BoxSettings) { s.MuPiHAT.Enabled = true }, powerCut: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			api, _ := standbyTestAPI(t, variant.mutate)
			if variant.powerCut {
				path := filepath.Join(deviceTreeRoot, "poweroff")
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "compatible"), []byte("gpio-poweroff\x00"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, found := powerCutGPIO(deviceTreeRoot); !found {
					t.Fatal("test power-cut overlay not detected")
				}
			}
			api.handlePowerButton(true)
			time.Sleep(3 * standbyLongPress)
			api.standby.mu.Lock()
			fired := api.standby.longFired
			api.standby.mu.Unlock()
			if !fired {
				t.Fatal("MuPiHAT/gpio-poweroff must not disable clean long-press shutdown")
			}
			api.handlePowerButton(false)
			if api.StandbyActive() {
				t.Fatal("long press must not toggle standby on release")
			}
		})
	}
}

// Verify that a held button with a MuPiHAT actually schedules a Linux
// poweroff through the system agent, not merely a local longFired flag.
func TestMuPiHATLongPressRequestsPoweroffFromActiveAndStandby(t *testing.T) {
	for _, startInStandby := range []bool{false, true} {
		name := "active"
		if startInStandby {
			name = "standby"
		}
		t.Run(name, func(t *testing.T) {
			api, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
				s.MuPiHAT.Enabled = true
			})
			standbyLongPress = 5 * time.Second
			if startInStandby {
				if err := api.EnterStandby("test setup"); err != nil {
					t.Fatal(err)
				}
				if !api.StandbyActive() {
					t.Fatal("failed to enter standby for test")
				}
			}
			agent, commands := fakeSystemAgent(t, map[string]any{"ok": true})
			api.Connectivity = agent
			api.handlePowerButton(true)
			api.standby.mu.Lock()
			gen := api.standby.pressGen
			api.standby.mu.Unlock()
			// Exercise the real threshold callback without depending on CI scheduling.
			// It keeps logging after the agent took the command: wait for it
			// before standbyTestAPI restores the paths it writes to.
			held := make(chan struct{})
			go func() {
				defer close(held)
				api.powerButtonHeld(gen)
			}()
			t.Cleanup(func() { <-held })
			deadline := time.After(3 * time.Second)
			for {
				select {
				case command := <-commands:
					if command["action"] != "power" {
						continue // wake-from-standby host action
					}
					if command["power_action"] != "poweroff" {
						t.Fatalf("expected poweroff, got %#v", command)
					}
					api.handlePowerButton(false)
					if api.StandbyActive() {
						t.Fatal("long-press release must never toggle standby")
					}
					return
				case <-deadline:
					t.Fatal("long press did not schedule poweroff through the system agent")
				}
			}
		})
	}
}

func TestDisabledLongPressStillTogglesStandbyOnRelease(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.MuPiHAT.Enabled = true
		s.Power.StandbyLongPressDisabled = true
	})
	api.handlePowerButton(true)
	time.Sleep(3 * standbyLongPress)
	api.standby.mu.Lock()
	fired := api.standby.longFired
	api.standby.mu.Unlock()
	if fired {
		t.Fatal("disabled long-press shutdown fired")
	}
	api.handlePowerButton(false)
	if !api.StandbyActive() {
		t.Fatal("with long-press disabled, release should still toggle standby")
	}
}

func TestReleaseBeforeLongPressThresholdDoesNotShutdownLater(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) { s.MuPiHAT.Enabled = true })
	api.handlePowerButton(true)
	time.Sleep(standbyLongPress / 2)
	api.handlePowerButton(false)
	time.Sleep(2 * standbyLongPress)
	api.standby.mu.Lock()
	fired := api.standby.longFired
	api.standby.mu.Unlock()
	if fired {
		t.Fatal("a released button must cancel pending shutdown")
	}
	if !api.StandbyActive() {
		t.Fatal("short press did not toggle standby")
	}
}

func TestStandbyBatteryThreshold(t *testing.T) {
	percent := 18
	status := MuPiHATStatus{HardwareAvailable: true, BatteryPresent: true, BatteryPercent: &percent}
	var state batteryMonitorState
	for i := 1; i < mupihatShutdownConfirmSamples; i++ {
		if standbyBatteryLow(&state, status, 20) {
			t.Fatalf("shut down after %d samples", i)
		}
	}
	if !standbyBatteryLow(&state, status, 20) {
		t.Fatal("confirmed low battery did not shut down")
	}
	charging := status
	charging.Charging = true
	if standbyBatteryLow(&state, charging, 20) || state.standbySamples != 0 {
		t.Fatal("charging must reset the count")
	}

	settings := store.BoxSettings{Power: store.PowerSettings{StandbyBatteryShutdownPercent: 15}}
	settings.MuPiHAT.BatteryAutoShutdownEnabled, settings.MuPiHAT.BatteryShutdownPercent = true, 25
	if got := standbyShutdownThreshold(settings); got != 25 {
		t.Fatalf("threshold %d, standby must not undercut the critical shutdown", got)
	}
	settings.MuPiHAT.BatteryShutdownPercent = 10
	if got := standbyShutdownThreshold(settings); got != 15 {
		t.Fatalf("threshold %d", got)
	}
}

// The UI is frozen only after it fetched the black-overlay flag.
func TestStandbyWaitsForTheUIToGoBlack(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	standbyUIBlackWait = 2 * time.Second
	done := make(chan struct{})
	go func() {
		api.blankUIBeforeFreeze()
		close(done)
	}()
	for i := 0; i < 2; i++ {
		time.Sleep(20 * time.Millisecond)
		select {
		case <-done:
			t.Fatalf("froze after %d UI polls", i)
		default:
		}
		if !api.uiStateResponse().Standby {
			t.Fatal("flag not raised")
		}
		api.standby.uiPolls.Add(1)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("did not continue after two polls")
	}
}

func TestLongPressNeverPlaysShortPressSound(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	standbyLongPress = 5 * time.Second
	old := playHardwarePowerButtonSound
	calls := 0
	playHardwarePowerButtonSound = func(*API) { calls++ }
	t.Cleanup(func() { playHardwarePowerButtonSound = old })
	api.handlePowerButton(true)
	api.standby.mu.Lock()
	gen := api.standby.pressGen
	api.standby.mu.Unlock()
	// Deterministic threshold callback: no timer scheduling dependency.
	api.powerButtonHeld(gen)
	api.powerButtonHeld(gen)
	api.handlePowerButton(false)
	if calls != 0 || api.StandbyActive() {
		t.Fatalf("long hold played %d short sounds, standby=%v", calls, api.StandbyActive())
	}
	events := strings.Join(readPowerEvents(), "\n")
	if strings.Count(events, "long-press-shutdown") != 1 {
		t.Fatalf("duplicate hold: %s", events)
	}
}

func TestLongPressLogsScheduledPoweroffAndOverlay(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	standbyLongPress = 5 * time.Second
	fakePowerCut(t, deviceTreeRoot, 4)
	agent, commands := fakeSystemAgent(t, map[string]any{"ok": true})
	api.Connectivity = agent
	api.handlePowerButton(true)
	api.standby.mu.Lock()
	gen := api.standby.pressGen
	api.standby.mu.Unlock()
	api.powerButtonHeld(gen)
	api.handlePowerButton(false)
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	select {
	case cmd := <-commands:
		if cmd["power_action"] != "poweroff" {
			t.Fatalf("unexpected request %v", cmd)
		}
	default:
		t.Fatal("no power request")
	}
	select {
	case cmd := <-commands:
		t.Fatalf("duplicate request %v", cmd)
	default:
	}
	events := strings.Join(readPowerEvents(), "\n")
	for _, want := range []string{"poweroff-request gpio-overlay-loaded=true gpio=4", "poweroff-scheduled"} {
		if !strings.Contains(events, want) {
			t.Fatalf("missing %s: %s", want, events)
		}
	}
	if api.StandbyActive() {
		t.Fatal("new short press must not enter standby while shutdown pending")
	}
}

func TestLongPressRetryAfterAcceptedButUncompletedPoweroff(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	standbyLongPress = 5 * time.Second
	old := systemdStillRunning
	t.Cleanup(func() { systemdStillRunning = old })
	api.standby.shutdownPending = true
	api.standby.shutdownScheduledAt = time.Now().Add(-time.Minute)
	api.shutdownSoundPlayed.Store(true)
	api.systemSoundPlayer().claimShutdown(true)
	systemdStillRunning = func() bool { return false }
	api.handlePowerButton(true)
	if !api.standby.pressedAt.IsZero() || !api.standby.shutdownPending {
		t.Fatal("retried while system state unconfirmed")
	}
	systemdStillRunning = func() bool { return true }
	api.handlePowerButton(true)
	if api.standby.pressedAt.IsZero() || api.standby.shutdownPending || api.shutdownSoundPlayed.Load() {
		t.Fatal("live box cannot retry")
	}
	api.handlePowerButton(false)
}
