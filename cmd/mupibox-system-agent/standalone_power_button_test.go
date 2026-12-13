package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/bootconfig"
	"mupibox/internal/powerbutton"
)

func TestPlainGPIOPowerButtonNeverCutsPower(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=audio=on\n"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, states, err := setPowerButtonBlock(path, true, 3)
	if err != nil || !changed || !bootconfig.Configured(states) {
		t.Fatalf("enable: changed=%v states=%+v err=%v", changed, states, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "dtoverlay=gpio-shutdown,gpio_pin=3,active_low=1,gpio_pull=up") {
		t.Fatalf("missing gpio shutdown: %s", raw)
	}
	if strings.Contains(string(raw), "gpio-poweroff") {
		t.Fatalf("plain supply must not have power cut: %s", raw)
	}
	changed, _, err = setPowerButtonBlock(path, true, 3)
	if err != nil || changed {
		t.Fatalf("second write must be noop changed=%v err=%v", changed, err)
	}
	changed, _, err = setPowerButtonBlock(path, true, 22)
	if err != nil || !changed {
		t.Fatalf("pin change changed=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "gpio_pin=3") || !strings.Contains(string(raw), "gpio_pin=22") {
		t.Fatalf("pin replacement failed: %s", raw)
	}
	changed, _, err = setPowerButtonBlock(path, false, 22)
	if err != nil || !changed {
		t.Fatalf("disable changed=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), powerbutton.ConfigBeginMarker) {
		t.Fatalf("stale power button block: %s", raw)
	}
}

func TestPlainPowerButtonPreservesExternalConflicts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setPowerButtonBlock(path, true, 3); err == nil {
		t.Fatal("conflicting external overlay must block save")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != original {
		t.Fatalf("modified unrelated configuration: %s", raw)
	}
	// A matching external overlay is reused and never duplicated.
	if _, _, err := setPowerButtonBlock(path, true, 17); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != original {
		t.Fatalf("duplicate external overlay: %s", raw)
	}
}

func TestPlainPowerButtonReplacedBySHIMAndHAT(t *testing.T) {
	for _, device := range []string{"shim", "hat"} {
		t.Run(device, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.txt")
			if err := os.WriteFile(path, []byte("dtparam=audio=off\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if _, _, err := setPowerButtonBlock(path, true, 3); err != nil {
				t.Fatal(err)
			}
			var err error
			if device == "shim" {
				_, _, err = setOnOffShimBlock(path, true)
			} else {
				_, _, err = setMuPiHATCoreBlock(path, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(path)
			if strings.Contains(string(raw), powerbutton.ConfigBeginMarker) {
				t.Fatalf("stale standalone block: %s", raw)
			}
			if !strings.Contains(string(raw), "gpio_pin=17") || !strings.Contains(string(raw), "gpio-poweroff") {
				t.Fatalf("missing board power path: %s", raw)
			}
		})
	}
}
