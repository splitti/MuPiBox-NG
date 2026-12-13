package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Bluetooth standby is a RUNTIME power state, not a boot configuration.
// A small persisted snapshot also survives an unexpected reboot while in
// standby; the system agent restores the radio on startup. No paired devices
// or BlueZ configuration are deleted.
var (
	standbyBluetoothRFKillRoot = "/sys/class/rfkill"
	standbyBluetoothSnapshot   = "/var/lib/mupibox-standby-bluetooth/state.json"
	standbyBluetoothShow       = bluetoothPoweredState
	standbyBluetoothPower      = bluetoothSetPowered
)

type savedBluetoothState struct {
	Soft       map[string]string `json:"soft"`
	Powered    bool              `json:"powered"`
	PowerKnown bool              `json:"power_known"`
}

func bluetoothPoweredState() (bool, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "bluetoothctl", "show").Output()
	if err != nil {
		return false, false
	}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Powered: ") {
			switch strings.TrimSpace(strings.TrimPrefix(line, "Powered: ")) {
			case "yes":
				return true, true
			case "no":
				return false, true
			}
		}
	}
	return false, false
}

// BlueZ can report org.bluez.Error.Busy for a moment immediately after
// clearing the rfkill soft block. A working controller may already be
// powered up by the time that command returns. Recheck and retry briefly;
// otherwise an ordinary wake would be reported as HTTP 502 even though
// Bluetooth was successfully restored.
var (
	bluetoothPowerRead    = bluetoothPoweredState
	bluetoothPowerAttempt = func(value string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "bluetoothctl", "power", value).CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	bluetoothRetryDelay = 600 * time.Millisecond
)

func bluetoothSetPowered(powered bool) error {
	value := "off"
	if powered {
		value = "on"
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if current, known := bluetoothPowerRead(); known && current == powered {
			return nil
		}
		output, err := bluetoothPowerAttempt(value)
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("bluetoothctl power %s: %w: %s", value, err, output)
		// Retry only the known transient BlueZ transition states.
		if !strings.Contains(output, "Busy") && !strings.Contains(output, "NotReady") {
			break
		}
		time.Sleep(bluetoothRetryDelay)
	}
	if current, known := bluetoothPowerRead(); known && current == powered {
		return nil
	}
	return lastErr
}

func bluetoothRadioPaths() ([]string, error) {
	entries, err := os.ReadDir(standbyBluetoothRFKillRoot)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "rfkill") {
			continue
		}
		base := filepath.Join(standbyBluetoothRFKillRoot, entry.Name())
		typ, err := os.ReadFile(filepath.Join(base, "type"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(typ)) == "bluetooth" {
			out = append(out, entry.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func bluetoothWriteSoft(name, value string) error {
	if value != "0" && value != "1" {
		return fmt.Errorf("invalid Bluetooth soft-block state")
	}
	if !strings.HasPrefix(name, "rfkill") || strings.ContainsAny(name, "/\\.") {
		return fmt.Errorf("invalid Bluetooth rfkill device")
	}
	root := filepath.Join(standbyBluetoothRFKillRoot, name)
	typ, err := os.ReadFile(filepath.Join(root, "type"))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(typ)) != "bluetooth" {
		return fmt.Errorf("%s is no longer a Bluetooth controller", name)
	}
	return os.WriteFile(filepath.Join(root, "soft"), []byte(value), 0o644)
}

func saveStandbyBluetoothState(state savedBluetoothState) error {
	if err := os.MkdirAll(filepath.Dir(standbyBluetoothSnapshot), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(standbyBluetoothSnapshot), ".bt-standby-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), standbyBluetoothSnapshot)
}

// setStandbyBluetooth is idempotent, and wake restores the radio to exactly
// its pre-standby soft-block and BlueZ power state. It never disables the
// bluetooth.service, unpairs controllers, changes overlays or needs reboot.
func setStandbyBluetooth(off bool) error {
	if off {
		if _, err := os.Stat(standbyBluetoothSnapshot); err == nil {
			return nil // repeat standby must not overwrite original state
		} else if !os.IsNotExist(err) {
			return err
		}
		paths, err := bluetoothRadioPaths()
		if err != nil {
			return err
		}
		if len(paths) == 0 {
			return nil
		} // no Bluetooth hardware
		state := savedBluetoothState{Soft: make(map[string]string)}
		for _, name := range paths {
			raw, err := os.ReadFile(filepath.Join(standbyBluetoothRFKillRoot, name, "soft"))
			if err != nil {
				return err
			}
			soft := strings.TrimSpace(string(raw))
			if soft != "0" && soft != "1" {
				return fmt.Errorf("invalid Bluetooth rfkill state %q", soft)
			}
			state.Soft[name] = soft
		}
		state.Powered, state.PowerKnown = standbyBluetoothShow()
		if err := saveStandbyBluetoothState(state); err != nil {
			return err
		}
		for _, name := range paths {
			if err := bluetoothWriteSoft(name, "1"); err != nil {
				rollbackErr := setStandbyBluetooth(false)
				return errors.Join(fmt.Errorf("disable Bluetooth %s: %w", name, err), rollbackErr)
			}
		}
		return nil
	}

	raw, err := os.ReadFile(standbyBluetoothSnapshot)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var state savedBluetoothState
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	var failures []error
	for name, value := range state.Soft {
		if err := bluetoothWriteSoft(name, value); err != nil {
			// Adapter absent after a reconnect or a different boot:
			// nothing is gained by unblocking an unrelated radio.
			if os.IsNotExist(err) {
				continue
			}
			failures = append(failures, fmt.Errorf("restore %s: %w", name, err))
		}
	}
	if len(failures) == 0 && state.PowerKnown {
		// Only after unblocking do we ask BlueZ to restore power.
		if err := standbyBluetoothPower(state.Powered); err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) > 0 {
		// Keep snapshot for a subsequent recovery attempt on wake/restart.
		return errors.Join(failures...)
	}
	return os.Remove(standbyBluetoothSnapshot)
}

// recoverStandbyBluetoothOnStart is a fail-safe for unexpected reboots or
// system-agent crashes during standby. systemd-rfkill may persist a temporary
// soft block across reboot, so a snapshot stored only in /run is insufficient.
// BlueZ can start after the agent: retry with bounded intervals. No work or
// settings changes occur in the normal case (no pending snapshot).
func recoverStandbyBluetoothOnStart() {
	if _, err := os.Stat(standbyBluetoothSnapshot); err != nil {
		return
	}
	go func() {
		for attempt := 0; attempt < 12; attempt++ {
			if err := setStandbyBluetooth(false); err == nil {
				return
			}
			time.Sleep(10 * time.Second)
		}
	}()
}
