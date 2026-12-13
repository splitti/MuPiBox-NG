package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBluetoothRecoveryClearsOnlyBluetoothSoftBlock(t *testing.T) {
	soft, _ := fakeBluetoothRFKill(t, "1")
	powered := false
	standbyBluetoothShow = func() (bool, bool) { return powered, true }
	powerCalls := 0
	standbyBluetoothPower = func(on bool) error {
		powerCalls++
		if !on {
			t.Fatal("recovery must not turn adapter off")
		}
		powered = true
		return nil
	}
	changed, err := recoverBluetoothRadio(context.Background())
	if err != nil || !changed || soft(0) != "0" || powerCalls != 1 {
		t.Fatalf("recovery changed=%v err=%v soft=%s calls=%d", changed, err, soft(0), powerCalls)
	}
	// Idempotent: do not repeatedly power-cycle a working connection.
	changed, err = recoverBluetoothRadio(context.Background())
	if err != nil || changed || powerCalls != 1 {
		t.Fatalf("repeat recovery changed=%v err=%v calls=%d", changed, err, powerCalls)
	}
	data, err := os.ReadFile(filepath.Join(standbyBluetoothRFKillRoot, "rfkill8", "soft"))
	if err != nil || string(data) != "0" {
		t.Fatal("Wi-Fi rfkill state must remain untouched")
	}
}

func TestBluetoothRecoveryRespectsStandby(t *testing.T) {
	soft, _ := fakeBluetoothRFKill(t, "1")
	if err := os.MkdirAll(filepath.Dir(standbyBluetoothSnapshot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standbyBluetoothSnapshot, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := recoverBluetoothRadio(context.Background()); err == nil || !strings.Contains(err.Error(), "standby") {
		t.Fatalf("expected explicit standby rejection: %v", err)
	}
	if soft(0) != "1" {
		t.Fatal("standby block overridden")
	}
}

func TestBluetoothRecoveryHonorsHardBlock(t *testing.T) {
	soft, calls := fakeBluetoothRFKill(t, "1")
	if err := os.WriteFile(filepath.Join(standbyBluetoothRFKillRoot, "rfkill0", "hard"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := recoverBluetoothRadio(context.Background()); err == nil || !strings.Contains(err.Error(), "hardware blocked") {
		t.Fatalf("expected hardware block error: %v", err)
	}
	if soft(0) != "1" || len(*calls) != 0 {
		t.Fatal("hard blocked radio must not be touched")
	}
}

func TestBluetoothRecoveryNoHardware(t *testing.T) {
	_, _ = fakeBluetoothRFKill(t)
	if _, err := recoverBluetoothRadio(context.Background()); err == nil || !strings.Contains(err.Error(), "no Bluetooth") {
		t.Fatalf("expected no-adapter error: %v", err)
	}
}
