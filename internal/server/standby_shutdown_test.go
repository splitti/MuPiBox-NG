package server

import (
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/updater"
)

func standbyShutdownAPI(t *testing.T, minutes int) (*API, <-chan map[string]any) {
	t.Helper()
	api, requests := displaySignalTestAPI(t, false)
	settings := api.standbySettings()
	settings.Power.StandbyEnabled = true
	settings.Power.StandbyShutdownMinutes = minutes
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	oldUnit, oldRetry, oldStatus := standbyShutdownUnit, standbyShutdownRetry, updateStatusPath
	updateStatusPath = filepath.Join(t.TempDir(), "status.json")
	standbyShutdownUnit, standbyShutdownRetry = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() {
		_ = api.ExitStandby("test end")
		time.Sleep(250 * time.Millisecond) // no timer may outlive the test
		standbyShutdownUnit, standbyShutdownRetry, updateStatusPath = oldUnit, oldRetry, oldStatus
	})
	return api, requests
}

func poweroffWithin(requests <-chan map[string]any, wait time.Duration) bool {
	timeout := time.After(wait)
	for {
		select {
		case request := <-requests:
			if request["action"] == "power" && request["power_action"] == "poweroff" {
				return true
			}
		case <-timeout:
			return false
		}
	}
}

func TestStandbyByButtonShutsDownLater(t *testing.T) {
	api, requests := standbyShutdownAPI(t, 2)
	api.toggleStandby("power button")
	if !api.StandbyActive() {
		t.Fatal("not in standby")
	}
	if poweroffWithin(requests, 80*time.Millisecond) {
		t.Fatal("shut down too early")
	}
	if !poweroffWithin(requests, 2*time.Second) {
		t.Fatal("box stayed on")
	}
}

func TestStandbyByButtonStaysOnByDefault(t *testing.T) {
	if store.NormalizeBoxSettings(store.BoxSettings{}).Power.StandbyShutdownMinutes != 0 {
		t.Fatal("must be off by default")
	}
	api, requests := standbyShutdownAPI(t, 0)
	api.toggleStandby("power button")
	if poweroffWithin(requests, 400*time.Millisecond) {
		t.Fatal("shut down without the setting")
	}
}

func TestWakingCancelsTheStandbyShutdown(t *testing.T) {
	api, requests := standbyShutdownAPI(t, 3)
	api.toggleStandby("power button")
	time.Sleep(20 * time.Millisecond)
	api.standby.mu.Lock()
	api.standby.lastToggle = time.Time{}
	api.standby.mu.Unlock()
	api.toggleStandby("power button")
	if api.StandbyActive() {
		t.Fatal("still in standby")
	}
	if poweroffWithin(requests, 600*time.Millisecond) {
		t.Fatal("shut down although the box was woken")
	}
}

func TestStandbyShutdownWaitsForAnUpdate(t *testing.T) {
	api, requests := standbyShutdownAPI(t, 1)
	status := updater.NewStatusStore(updateStatusPath)
	if err := status.Write(updater.Status{State: updater.StateRunning}); err != nil {
		t.Fatal(err)
	}
	api.toggleStandby("power button")
	if poweroffWithin(requests, 500*time.Millisecond) {
		t.Fatal("shut down although an update is running")
	}
	if err := status.Write(updater.Status{State: updater.StateDone}); err != nil {
		t.Fatal(err)
	}
	if !poweroffWithin(requests, 2*time.Second) {
		t.Fatal("no retry after the update")
	}
}

func TestStandbyShutdownMinutesAreValidated(t *testing.T) {
	api, _ := standbyShutdownAPI(t, 0)
	for minutes, ok := range map[int]bool{-1: false, 0: true, 1440: true, 1441: false} {
		settings := api.standbySettings()
		settings.Power.StandbyShutdownMinutes = minutes
		if err := store.ValidateBoxSettings(settings); (err == nil) != ok {
			t.Errorf("%d minutes: %v", minutes, err)
		}
	}
}
