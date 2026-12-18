package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func fakeStandbyHost(t *testing.T) (calls *[]string) {
	t.Helper()
	dir := t.TempDir()
	var log []string
	oldDropIn, oldState, oldLEDs, oldCtl, oldPS, oldBacklight, oldGov, oldIfaces, oldActive := logindDropInPath, standbyLEDState, sysClassLEDs, standbySystemctl, standbySetWiFiPS, standbyBacklight, standbyGovernor, standbyWiFiIfaces, standbyUnitActive
	oldBlank, oldMarker := fbBlankPath, displaySignalMarker
	oldBTRoot, oldBTSnapshot := standbyBluetoothRFKillRoot, standbyBluetoothSnapshot
	oldFrozen, oldFrozenFile := standbyUnitFrozen, standbyFrozenUnitsFile
	standbyFrozenUnitsFile = filepath.Join(dir, "frozen-units.json")
	standbyUnitFrozen = func(context.Context, string) bool { return false }
	// No Bluetooth hardware and no snapshot unless a test fakes them: never
	// the real /sys/class/rfkill or /var/lib here.
	standbyBluetoothRFKillRoot = filepath.Join(dir, "rfkill")
	standbyBluetoothSnapshot = filepath.Join(dir, "bt-state.json")
	// No framebuffer console unless a test creates one: never /sys here.
	fbBlankPath = filepath.Join(dir, "fb0", "blank")
	displaySignalMarker = filepath.Join(dir, "display-signal-off")
	logindDropInPath = filepath.Join(dir, "logind.conf.d", "50-mupibox-standby.conf")
	standbyLEDState = filepath.Join(dir, "standby-leds.json")
	sysClassLEDs = filepath.Join(dir, "leds")
	for name, trigger := range map[string]string{"ACT": "none rc-feedback [mmc0] timer", "PWR": "none [default-on] heartbeat"} {
		if err := os.MkdirAll(filepath.Join(sysClassLEDs, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sysClassLEDs, name, "trigger"), []byte(trigger), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sysClassLEDs, name, "brightness"), []byte("255"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	standbySystemctl = func(_ context.Context, args ...string) error {
		log = append(log, "systemctl "+strings.Join(args, " "))
		return nil
	}
	standbySetWiFiPS = func(_ context.Context, iface string, on bool) error {
		state := "off"
		if on {
			state = "on"
		}
		log = append(log, "power_save "+iface+" "+state)
		return nil
	}
	standbyBacklight = func(power string, _ int) (displayBacklightStatus, error) {
		log = append(log, "backlight "+power)
		return displayBacklightStatus{}, nil
	}
	standbyGovernor = func(mode string) error {
		log = append(log, "governor "+mode)
		return nil
	}
	standbyWiFiIfaces = func() []string { return []string{"wlan1"} }
	// Only the network-neighborhood daemon runs on this fake host.
	standbyUnitActive = func(_ context.Context, unit string) bool {
		return unit == "wsdd2.service"
	}
	t.Cleanup(func() {
		logindDropInPath, standbyLEDState, sysClassLEDs, standbySystemctl, standbySetWiFiPS, standbyBacklight, standbyGovernor, standbyWiFiIfaces, standbyUnitActive = oldDropIn, oldState, oldLEDs, oldCtl, oldPS, oldBacklight, oldGov, oldIfaces, oldActive
		fbBlankPath, displaySignalMarker = oldBlank, oldMarker
		standbyBluetoothRFKillRoot, standbyBluetoothSnapshot = oldBTRoot, oldBTSnapshot
		standbyUnitFrozen, standbyFrozenUnitsFile = oldFrozen, oldFrozenFile
	})
	return &log
}

func readLED(t *testing.T, name, file string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(sysClassLEDs, name, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestPowerKeyModeWritesTheLogindDropInOnlyOnChange(t *testing.T) {
	calls := fakeStandbyHost(t)
	changed, err := setPowerKeyMode(context.Background(), true)
	if err != nil || !changed {
		t.Fatalf("enable: changed=%t err=%v", changed, err)
	}
	raw, err := os.ReadFile(logindDropInPath)
	if err != nil || !strings.Contains(string(raw), "HandlePowerKey=ignore") {
		t.Fatalf("drop-in: %q %v", raw, err)
	}
	if changed, _ := setPowerKeyMode(context.Background(), true); changed {
		t.Fatal("unchanged mode must not reload logind")
	}
	if changed, err := setPowerKeyMode(context.Background(), false); err != nil || !changed {
		t.Fatalf("disable: changed=%t err=%v", changed, err)
	}
	if _, err := os.Stat(logindDropInPath); !os.IsNotExist(err) {
		t.Fatal("drop-in must be removed so logind shuts down on press again")
	}
	reloads := 0
	for _, call := range *calls {
		if call == "systemctl reload systemd-logind.service" {
			reloads++
		}
	}
	if reloads != 2 {
		t.Fatalf("%d logind reloads, want 2: %v", reloads, *calls)
	}
}

func TestStandbyHostSwitchesOffAndRestoresEverything(t *testing.T) {
	calls := fakeStandbyHost(t)
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true, DisplayBrightness: 80}); err != nil {
		t.Fatal(err)
	}
	want := []string{"backlight off", "systemctl freeze mupibox-ui.service", "systemctl freeze wsdd2.service", "governor powersave", "power_save wlan1 on"}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("enter: %v, want %v", *calls, want)
	}
	if readLED(t, "ACT", "trigger") != "none" || readLED(t, "PWR", "brightness") != "0" {
		t.Fatal("board LEDs must be off in standby")
	}
	// A second enter (e.g. agent retry) must not overwrite the saved triggers.
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true}); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: false, PerformanceMode: "performance", DisplayBrightness: 80, WiFiPowerSave: false}); err != nil {
		t.Fatal(err)
	}
	want = []string{"governor performance", "power_save wlan1 off", "systemctl thaw wsdd2.service", "systemctl thaw mupibox-ui.service", "backlight on"}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("exit: %v, want %v", *calls, want)
	}
	if readLED(t, "ACT", "trigger") != "mmc0" || readLED(t, "PWR", "trigger") != "default-on" {
		t.Fatalf("triggers not restored: %q %q", readLED(t, "ACT", "trigger"), readLED(t, "PWR", "trigger"))
	}
	if _, err := os.Stat(standbyLEDState); !os.IsNotExist(err) {
		t.Fatal("LED state file must be removed after restoring")
	}
}

func TestLEDTriggerHelpers(t *testing.T) {
	if got := activeLEDTrigger("none rc-feedback [mmc0] timer"); got != "mmc0" {
		t.Fatalf("%q", got)
	}
	if !validLEDTrigger("default-on") || validLEDTrigger("x; rm -rf") || validLEDTrigger("") {
		t.Fatal("trigger validation")
	}
}

// With a framebuffer console and SignalOff, standby stops the UI and powers
// the output down instead of freezing; waking unblanks and starts the UI it
// stopped. Without the marker (UI stopped on purpose) waking leaves it off.
func TestStandbySignalOffStopsTheUIAndPowersTheOutputDown(t *testing.T) {
	calls := fakeStandbyHost(t)
	if err := os.MkdirAll(filepath.Dir(fbBlankPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fbBlankPath, []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true, SignalOff: true}); err != nil {
		t.Fatal(err)
	}
	if blank, _ := os.ReadFile(fbBlankPath); string(blank) != "4" || !slices.Contains(*calls, "systemctl stop mupibox-ui.service") || slices.Contains(*calls, "systemctl freeze mupibox-ui.service") {
		t.Fatalf("enter: blank=%q calls=%v", blank, *calls)
	}
	*calls = nil
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: false}); err != nil {
		t.Fatal(err)
	}
	if blank, _ := os.ReadFile(fbBlankPath); string(blank) != "0" || !slices.Contains(*calls, "systemctl start mupibox-ui.service") {
		t.Fatalf("exit: blank=%q calls=%v", blank, *calls)
	}
	if _, err := os.Stat(displaySignalMarker); !os.IsNotExist(err) {
		t.Fatalf("marker left behind: %v", err)
	}
	*calls = nil
	if err := setDisplaySignal(context.Background(), true); err != nil || slices.Contains(*calls, "systemctl start mupibox-ui.service") {
		t.Fatalf("a UI the agent did not stop must stay stopped: %v %v", err, *calls)
	}
}

// The backend sends power-key-mode on every start. After a restart during
// standby no wake follows, so this call must also undo the frozen services
// and the Bluetooth radio, restoring only what standby itself changed.
func TestPowerKeyModeAfterBackendRestartInStandbyRestoresServicesAndBluetooth(t *testing.T) {
	calls := fakeStandbyHost(t)
	soft, _ := fakeBluetoothRFKill(t, "0") // radio on before standby
	ctx := context.Background()
	if err := setStandbyHost(ctx, standbyHostRequest{Active: true, BluetoothOff: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, "systemctl freeze wsdd2.service") || soft(0) != "1" {
		t.Fatalf("precondition: standby must freeze wsdd2 and block Bluetooth: %v soft=%s", *calls, soft(0))
	}
	*calls = nil

	if _, err := setPowerKeyMode(ctx, true); err != nil { // backend restarted
		t.Fatal(err)
	}
	if !slices.Contains(*calls, "systemctl thaw wsdd2.service") {
		t.Fatalf("frozen service stays frozen after a backend restart: %v", *calls)
	}
	for _, call := range *calls {
		if strings.Contains(call, "sendspin") || strings.Contains(call, "nmbd") || strings.HasPrefix(call, "systemctl start") {
			t.Fatalf("services that were not running must stay untouched: %v", *calls)
		}
	}
	if soft(0) != "0" {
		t.Fatal("Bluetooth stays blocked after a backend restart in standby")
	}
	if _, err := os.Stat(standbyBluetoothSnapshot); !os.IsNotExist(err) {
		t.Fatal("Bluetooth snapshot must be consumed by the restore")
	}
}

func TestPowerKeyModeAfterBackendRestartKeepsBluetoothThatWasOff(t *testing.T) {
	fakeStandbyHost(t)
	soft, _ := fakeBluetoothRFKill(t, "1") // radio already blocked before standby
	ctx := context.Background()
	if err := setStandbyHost(ctx, standbyHostRequest{Active: true, BluetoothOff: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := setPowerKeyMode(ctx, true); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "1" {
		t.Fatal("a radio that was off before standby must stay off")
	}
}

// systemctlCalls returns the calls with this verb, sorted: wake and the
// backend-restart recovery thaw the UI and the services in different order.
func systemctlCalls(calls []string, verb string) []string {
	var out []string
	for _, call := range calls {
		if strings.HasPrefix(call, "systemctl "+verb+" ") {
			out = append(out, call)
		}
	}
	slices.Sort(out)
	return out
}

// A unit frozen by someone else before standby (here nmbd) is neither
// recorded nor thawed, on wake or after a backend restart.
func TestStandbyLeavesAForeignFreezeAlone(t *testing.T) {
	ctx := context.Background()
	for _, leave := range []string{"wake", "backend restart"} {
		t.Run(leave, func(t *testing.T) {
			calls := fakeStandbyHost(t)
			standbyUnitActive = func(_ context.Context, unit string) bool { return unit == "wsdd2.service" || unit == "nmbd.service" }
			standbyUnitFrozen = func(_ context.Context, unit string) bool { return unit == "nmbd.service" }
			if err := setStandbyHost(ctx, standbyHostRequest{Active: true}); err != nil {
				t.Fatal(err)
			}
			if got := systemctlCalls(*calls, "freeze"); !reflect.DeepEqual(got, []string{"systemctl freeze mupibox-ui.service", "systemctl freeze wsdd2.service"}) {
				t.Fatalf("freeze calls %v", got)
			}
			*calls = nil
			var err error
			if leave == "wake" {
				err = setStandbyHost(ctx, standbyHostRequest{Active: false})
			} else {
				_, err = setPowerKeyMode(ctx, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := systemctlCalls(*calls, "thaw"); !reflect.DeepEqual(got, []string{"systemctl thaw mupibox-ui.service", "systemctl thaw wsdd2.service"}) {
				t.Fatalf("thaw calls %v: only what standby froze may be thawed", got)
			}
			if _, err := os.Stat(standbyFrozenUnitsFile); !os.IsNotExist(err) {
				t.Fatal("the record must be removed after the thaw")
			}
		})
	}
}

// Repeated cycles: a second enter keeps the record, every leave consumes it,
// and a backend start on an awake box thaws nothing.
func TestStandbyRepeatedCyclesThawOnlyRecordedUnits(t *testing.T) {
	ctx := context.Background()
	calls := fakeStandbyHost(t)
	for cycle := 0; cycle < 3; cycle++ {
		if err := setStandbyHost(ctx, standbyHostRequest{Active: true}); err != nil {
			t.Fatal(err)
		}
		if err := setStandbyHost(ctx, standbyHostRequest{Active: true}); err != nil { // agent retry
			t.Fatal(err)
		}
		*calls = nil
		if cycle%2 == 0 {
			if _, err := setPowerKeyMode(ctx, true); err != nil {
				t.Fatal(err)
			}
		} else if err := setStandbyHost(ctx, standbyHostRequest{Active: false}); err != nil {
			t.Fatal(err)
		}
		if got := systemctlCalls(*calls, "thaw"); !slices.Contains(got, "systemctl thaw wsdd2.service") {
			t.Fatalf("cycle %d: wsdd2 not thawed: %v", cycle, got)
		}
		*calls = nil
		if _, err := setPowerKeyMode(ctx, true); err != nil { // later backend start, box awake
			t.Fatal(err)
		}
		for _, call := range *calls {
			if strings.HasPrefix(call, "systemctl thaw wsdd2") || strings.HasPrefix(call, "systemctl start") || strings.HasPrefix(call, "systemctl enable") {
				t.Fatalf("cycle %d: awake backend start touched services: %v", cycle, *calls)
			}
		}
	}
}

// Without a written record nothing is frozen, so nothing can stay frozen.
func TestStandbyRecordWriteFailureFreezesNoService(t *testing.T) {
	calls := fakeStandbyHost(t)
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	standbyFrozenUnitsFile = filepath.Join(blocker, "frozen-units.json")
	err := setStandbyHost(context.Background(), standbyHostRequest{Active: true})
	if err == nil || !strings.Contains(err.Error(), "record frozen services") {
		t.Fatalf("missing error for the failed record: %v", err)
	}
	if slices.Contains(*calls, "systemctl freeze wsdd2.service") {
		t.Fatalf("a service was frozen without a record: %v", *calls)
	}
	if !slices.Contains(*calls, "systemctl freeze mupibox-ui.service") {
		t.Fatalf("the rest of standby must still apply: %v", *calls)
	}
}

// An unreadable record cannot say whose freeze it is: thaw the active units
// as before, rather than leave a service frozen.
func TestStandbyUnreadableRecordThawsActiveUnits(t *testing.T) {
	calls := fakeStandbyHost(t)
	if err := os.WriteFile(standbyFrozenUnitsFile, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setPowerKeyMode(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, "systemctl thaw wsdd2.service") {
		t.Fatalf("active unit not thawed with an unreadable record: %v", *calls)
	}
	if _, err := os.Stat(standbyFrozenUnitsFile); !os.IsNotExist(err) {
		t.Fatal("the unreadable record must be removed")
	}
}

// A recorded unit that was stopped during standby (Sendspin switched off) is
// not thawed (thaw fails on an inactive unit), and the record still goes.
func TestStandbyRecordedUnitStoppedDuringStandbyIsSkipped(t *testing.T) {
	calls := fakeStandbyHost(t)
	standbyUnitActive = func(_ context.Context, unit string) bool {
		return unit == "wsdd2.service" || unit == "mupibox-sendspin.service"
	}
	ctx := context.Background()
	if err := setStandbyHost(ctx, standbyHostRequest{Active: true}); err != nil {
		t.Fatal(err)
	}
	standbyUnitActive = func(_ context.Context, unit string) bool { return unit == "wsdd2.service" }
	*calls = nil
	if _, err := setPowerKeyMode(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := systemctlCalls(*calls, "thaw"); !reflect.DeepEqual(got, []string{"systemctl thaw mupibox-ui.service", "systemctl thaw wsdd2.service"}) {
		t.Fatalf("thaw calls %v", got)
	}
	if _, err := os.Stat(standbyFrozenUnitsFile); !os.IsNotExist(err) {
		t.Fatal("the record must be removed")
	}
}
