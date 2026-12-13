package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fakeBluetoothRFKill(t *testing.T, softValues ...string) (func(int) string, *[]bool) {
	t.Helper()
	oldRoot, oldSaved, oldShow, oldPower := standbyBluetoothRFKillRoot, standbyBluetoothSnapshot, standbyBluetoothShow, standbyBluetoothPower
	root := t.TempDir()
	standbyBluetoothRFKillRoot = filepath.Join(root, "rfkill")
	standbyBluetoothSnapshot = filepath.Join(root, "runtime", "bt-state.json")
	if err := os.MkdirAll(standbyBluetoothRFKillRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, value := range softValues {
		path := filepath.Join(standbyBluetoothRFKillRoot, "rfkill"+string(rune('0'+i)))
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "type"), []byte("bluetooth"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "soft"), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "hard"), []byte("0"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A non-Bluetooth rfkill entry must not be modified.
	wifi := filepath.Join(standbyBluetoothRFKillRoot, "rfkill8")
	if err := os.MkdirAll(wifi, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wifi, "type"), []byte("wlan"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wifi, "soft"), []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []bool
	standbyBluetoothShow = func() (bool, bool) { return true, true }
	standbyBluetoothPower = func(powered bool) error { calls = append(calls, powered); return nil }
	t.Cleanup(func() {
		standbyBluetoothRFKillRoot, standbyBluetoothSnapshot, standbyBluetoothShow, standbyBluetoothPower = oldRoot, oldSaved, oldShow, oldPower
	})
	soft := func(i int) string {
		t.Helper()
		name := filepath.Join(standbyBluetoothRFKillRoot, "rfkill"+string(rune('0'+i)), "soft")
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return soft, &calls
}

func TestStandbyBluetoothRestoresPreexistingStateAndIdempotence(t *testing.T) {
	soft, calls := fakeBluetoothRFKill(t, "0", "1")
	if err := setStandbyBluetooth(true); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "1" || soft(1) != "1" {
		t.Fatal("both Bluetooth radios must be blocked in standby")
	}
	raw, err := os.ReadFile(standbyBluetoothSnapshot)
	if err != nil || len(raw) == 0 {
		t.Fatal("original state not saved", err)
	}
	if err := setStandbyBluetooth(true); err != nil {
		t.Fatal(err)
	}
	if err := setStandbyBluetooth(false); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "0" || soft(1) != "1" {
		t.Fatal("original per-radio block states not restored")
	}
	if !reflect.DeepEqual(*calls, []bool{true}) {
		t.Fatalf("unexpected BlueZ restore commands %v", *calls)
	}
	if _, err := os.Stat(standbyBluetoothSnapshot); !os.IsNotExist(err) {
		t.Fatal("snapshot not removed on wake")
	}
	if err := setStandbyBluetooth(false); err != nil {
		t.Fatal(err)
	}
}

func TestStandbyBluetoothInitiallyPoweredOffRemainsOff(t *testing.T) {
	soft, calls := fakeBluetoothRFKill(t, "0")
	standbyBluetoothShow = func() (bool, bool) { return false, true }
	if err := setStandbyBluetooth(true); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "1" {
		t.Fatal("radio still on in standby")
	}
	if err := setStandbyBluetooth(false); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "0" || !reflect.DeepEqual(*calls, []bool{false}) {
		t.Fatalf("original powered-off state not restored: soft=%s calls=%v", soft(0), *calls)
	}
}

func TestStandbyBluetoothNoHardwareIsNoOp(t *testing.T) {
	_, calls := fakeBluetoothRFKill(t)
	if err := setStandbyBluetooth(true); err != nil {
		t.Fatal(err)
	}
	if err := setStandbyBluetooth(false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatal("should not contact BlueZ without a Bluetooth adapter")
	}
	if _, err := os.Stat(standbyBluetoothSnapshot); !os.IsNotExist(err) {
		t.Fatal("unexpected snapshot", err)
	}
}

func TestStandbyHostOnlyTouchesBluetoothWhenOptedIn(t *testing.T) {
	fakeStandbyHost(t)
	soft, calls := fakeBluetoothRFKill(t, "0")
	// Regular standby must not change Bluetooth at all.
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true}); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "0" {
		t.Fatal("Bluetooth changed without opt-in")
	}
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: false}); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "0" || len(*calls) != 0 {
		t.Fatal("no-op wake changed Bluetooth")
	}

	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true, BluetoothOff: true}); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "1" {
		t.Fatal("Bluetooth was not blocked on standby entry")
	}
	// Even if the admin option was changed while sleeping, wake restores.
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: false}); err != nil {
		t.Fatal(err)
	}
	if soft(0) != "0" || !reflect.DeepEqual(*calls, []bool{true}) {
		t.Fatalf("Bluetooth not restored after wake: soft=%s calls=%v", soft(0), *calls)
	}
}

// A real Pi 4 can return org.bluez.Error.Busy immediately after unblocking,
// even when its BlueZ controller is already returning to Powered: yes.
func TestBluetoothPowerOnBusyEventuallyRestores(t *testing.T) {
	oldRead, oldAttempt, oldDelay := bluetoothPowerRead, bluetoothPowerAttempt, bluetoothRetryDelay
	t.Cleanup(func() { bluetoothPowerRead, bluetoothPowerAttempt, bluetoothRetryDelay = oldRead, oldAttempt, oldDelay })
	bluetoothRetryDelay = 0
	powered := false
	attempts := 0
	bluetoothPowerRead = func() (bool, bool) { return powered, true }
	bluetoothPowerAttempt = func(value string) (string, error) {
		if value != "on" {
			t.Fatalf("unexpected command: %s", value)
		}
		attempts++
		if attempts == 1 {
			return "Failed to set power on: org.bluez.Error.Busy", errors.New("exit status 1")
		}
		powered = true
		return "Changing power on succeeded", nil
	}
	if err := bluetoothSetPowered(true); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || !powered {
		t.Fatalf("BlueZ Busy retry: attempts=%d, powered=%v", attempts, powered)
	}
}

func TestBluetoothBusyErrorAlreadyPoweredIsSuccess(t *testing.T) {
	oldRead, oldAttempt, oldDelay := bluetoothPowerRead, bluetoothPowerAttempt, bluetoothRetryDelay
	t.Cleanup(func() { bluetoothPowerRead, bluetoothPowerAttempt, bluetoothRetryDelay = oldRead, oldAttempt, oldDelay })
	bluetoothRetryDelay = 0
	powered := false
	bluetoothPowerRead = func() (bool, bool) { return powered, true }
	attempts := 0
	bluetoothPowerAttempt = func(value string) (string, error) {
		attempts++
		powered = true // Async BlueZ state changed while command reported Busy.
		return "org.bluez.Error.Busy", errors.New("exit status 1")
	}
	if err := bluetoothSetPowered(true); err != nil {
		t.Fatalf("Busy with powered radio should not fail wake: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("expected one attempt, got %d", attempts)
	}
}
