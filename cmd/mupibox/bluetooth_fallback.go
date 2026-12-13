package main

import (
	"fmt"
	"strings"

	"mupibox/internal/store"
)

// preferredBluetoothOutput reports whether a Bluetooth device remains the
// user's selected output. Runtime fallback to ALSA must NEVER rewrite this
// preference, otherwise automatic reconnect after the device returns is lost.
// An explicit user selection of "local" cancels automatic reconnection.
func preferredBluetoothOutput(stateStore *store.Store, address string) (bool, error) {
	current, ok, err := stateStore.LoadBoxSettings()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, fmt.Errorf("box settings not initialized")
	}
	return strings.EqualFold(strings.TrimSpace(current.Output.TargetID), "bluetooth:"+address), nil
}
