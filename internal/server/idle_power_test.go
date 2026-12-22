package server

import (
	"os"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

func TestIdlePowerRequiresConfiguredStage(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "off"}}
	})
	if err := api.IdlePower("standby"); err == nil || api.StandbyActive() {
		t.Fatalf("unconfigured standby: %v", err)
	}
}

// Standby must suppress touch regardless of whether idle or a button entered it.
func TestIdleStandbyRequiresUsablePowerButton(t *testing.T) {
	api, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Power.StandbyEnabled = false
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 10, Action: "standby"}}
	})
	if err := api.IdlePower("standby"); err == nil || api.StandbyActive() {
		t.Fatalf("standby without enabled power button: %v", err)
	}
	// Simulate a display-only Pi whose kernel has no KEY_POWER device.
	settings, _ := api.currentSettings()
	settings.Power.StandbyEnabled = true
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inputDevicesFile, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := api.IdlePower("standby"); err == nil || api.StandbyActive() {
		t.Fatalf("standby without physical power button: %v", err)
	}
}

func TestIdleStandbyKeepsTouchDisabled(t *testing.T) {
	api, grab := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "off"}, {AfterSeconds: 600, Action: "standby"}}
	})
	// Short presses only. Each press and release syncs the power event log to
	// disk; on a slow disk that alone can exceed the 60 ms test threshold and
	// turn the press into a long press. standbyTestAPI restores the value.
	standbyLongPress = 5 * time.Second
	if err := api.IdlePower("standby"); err != nil || !api.StandbyActive() {
		t.Fatalf("idle standby: %v active=%v", err, api.StandbyActive())
	}
	grab.mu.Lock()
	touched := grab.grabbed["event3"]
	grab.mu.Unlock()
	if !touched || len(api.standby.touch) != 1 {
		t.Fatal("idle standby did not exclusively grab the touchscreen")
	}
	time.Sleep(80 * time.Millisecond)
	if !api.StandbyActive() {
		t.Fatal("idle standby unexpectedly woke without the power button")
	}
	api.handlePowerButton(true)
	api.handlePowerButton(false)
	if api.StandbyActive() || grab.released != 1 {
		t.Fatalf("power button must wake idle standby and release touch; active=%v released=%d", api.StandbyActive(), grab.released)
	}
}

func TestIdleShutdownAfterStandby(t *testing.T) {
	after, ok := idleShutdownAfterStandby([]store.IdleStep{{AfterSeconds: 60, Action: "off"}, {AfterSeconds: 600, Action: "standby"}, {AfterSeconds: 3600, Action: "shutdown"}})
	if !ok || after != time.Hour {
		t.Fatalf("after = %v %v", after, ok)
	}
	if _, ok := idleShutdownAfterStandby([]store.IdleStep{{AfterSeconds: 60, Action: "off"}, {AfterSeconds: 3600, Action: "shutdown"}}); ok {
		t.Fatal("no standby stage")
	}
}

// A paused queue retains its playback identity and position but follows
// the stopped idle chain. Active playback still blocks destructive stages.
func TestPausedQueueUsesStoppedIdleStages(t *testing.T) {
	api, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80, IdleStepsConfigured: true, IdleStopped: []store.IdleStep{{AfterSeconds: 60, Action: "screensaver"}, {AfterSeconds: 60, Action: "standby"}, {AfterSeconds: 60, Action: "shutdown"}}},
		Theme:   "modern-dark",
	}))
	if err != nil {
		t.Fatal(err)
	}
	api.Store = db
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := api.IdlePower("shutdown"); err != errIdlePowerPlaying {
		t.Fatalf("active music must block shutdown: %v", err)
	}
	if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	before := api.Player.Status()
	if before.State != "paused" || api.uiStateResponse().Playing {
		t.Fatal("paused playback must be inactive for idle power")
	}
	// No real system agent: reaching this error proves the playback guard
	// allowed pause, without sending a poweroff request.
	if err := api.IdlePower("shutdown"); err == nil || err.Error() != "system agent unavailable" {
		t.Fatalf("paused queue must allow idle shutdown: %v", err)
	}
	after := api.Player.Status()
	if after.State != "paused" || after.Index != before.Index || len(after.Queue) != len(before.Queue) {
		t.Fatal("idle guard must not alter paused queue")
	}
	if err := api.Player.Execute(core.Command{Action: "play"}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if !api.uiStateResponse().Playing || api.IdlePower("standby") != errIdlePowerPlaying {
		t.Fatal("resumed playback must protect against idle standby")
	}
}

func TestStoppedQueueMayUseStoppedIdleStages(t *testing.T) {
	api, folderID := localTestAPI(t)
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := api.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if api.uiStateResponse().Playing {
		t.Fatal("stopped queue must allow configured idle sequence")
	}
}

func TestPausedSpotifyUsesStoppedIdleStages(t *testing.T) {
	a, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "shutdown"}}
	})
	manager := &fakeSpotifyManager{status: pausedStatus(), client: &fakeSpotifyClient{}}
	a.Spotify = manager
	if a.uiStateResponse().Playing {
		t.Fatal("paused Spotify must be inactive for idle power")
	}
	if err := a.IdlePower("shutdown"); err == nil || err.Error() != "system agent unavailable" {
		t.Fatalf("paused Spotify must allow idle shutdown: %v", err)
	}
	manager.setStatus(externallyPlaying())
	if !a.uiStateResponse().Playing || a.IdlePower("shutdown") != errIdlePowerPlaying {
		t.Fatal("playing Spotify must block idle shutdown")
	}
}
