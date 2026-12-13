package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// recoverBluetoothRadio is called only for a configuration-enabled Bluetooth
// radio (boot enable or an explicit user scan/connect request). It must not
// override the user's standby policy, a physical rfkill switch, or Wi-Fi.
// Avoid a global rfkill unblock: the sysfs writes target Bluetooth radios only.
func recoverBluetoothRadio(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, err := os.Stat(standbyBluetoothSnapshot); err == nil {
		return false, errors.New("Bluetooth is intentionally off in standby; wake the box first")
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("check Bluetooth standby state: %w", err)
	}

	radios, err := bluetoothRadioPaths()
	if err != nil {
		return false, fmt.Errorf("inspect Bluetooth rfkill: %w", err)
	}
	var blocked []string
	// Check every adapter before changing *any* so a hard-blocked controller
	// cannot leave the others unexpectedly unblocked.
	for _, name := range radios {
		base := filepath.Join(standbyBluetoothRFKillRoot, name)
		hard, err := os.ReadFile(filepath.Join(base, "hard"))
		if err != nil {
			return false, fmt.Errorf("read %s hardware block: %w", name, err)
		}
		if strings.TrimSpace(string(hard)) == "1" {
			return false, fmt.Errorf("Bluetooth adapter %s is hardware blocked; check the device or firmware", name)
		}
		soft, err := os.ReadFile(filepath.Join(base, "soft"))
		if err != nil {
			return false, fmt.Errorf("read %s software block: %w", name, err)
		}
		switch strings.TrimSpace(string(soft)) {
		case "1":
			blocked = append(blocked, name)
		case "0":
		default:
			return false, fmt.Errorf("unexpected rfkill state for %s", name)
		}
	}
	if len(radios) == 0 {
		return false, errors.New("no Bluetooth rfkill adapter found; unable to recover controller")
	}
	if powered, known := standbyBluetoothShow(); powered && known && len(blocked) == 0 {
		return false, nil
	}
	for _, name := range blocked {
		if err := bluetoothWriteSoft(name, "0"); err != nil {
			return false, fmt.Errorf("unblock %s: %w", name, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return len(blocked) > 0, err
	}
	if err := standbyBluetoothPower(true); err != nil {
		return len(blocked) > 0, fmt.Errorf("Bluetooth adapter could not be powered on after unblocking: %w", err)
	}
	// The controller can take a moment to report Powered: yes after BlueZ
	// returns from the power command. Do not report a false negative.
	ready := false
	for attempt := 0; attempt < 8; attempt++ {
		if powered, known := standbyBluetoothShow(); known && powered {
			ready = true
			break
		}
		select {
		case <-ctx.Done():
			return len(blocked) > 0, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	if !ready {
		return len(blocked) > 0, errors.New("Bluetooth adapter is still not powered after recovery")
	}
	log.Printf("Bluetooth radio recovered on explicit enable/connect/scan (soft-blocks cleared: %d)", len(blocked))
	return true, nil
}
