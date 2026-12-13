package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// EnsureBluetoothReady is an opt-in recovery hook. Callers MUST check the
// saved Bluetooth.Enabled setting, and call this only for boot activation or
// an explicit scan/pair/connect. Passive polling must never wake the radio.
func (m *Manager) EnsureBluetoothReady(ctx context.Context) error {
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return errors.New("Bluetooth is unavailable: bluetoothctl is not installed")
	}
	// BlueZ might be running but not yet expose a controller right after boot.
	// Wait a bounded interval instead of failing the persisted enabled setting.
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		statusCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		output, err := r.Run(statusCtx, "", "bluetoothctl", "show")
		cancel()
		if err != nil {
			lastErr = fmt.Errorf("cannot inspect Bluetooth controller; check bluetooth.service: %w", err)
		} else {
			switch strings.ToLower(strings.TrimSpace(parseBluetoothValue(output, "Powered"))) {
			case "yes":
				return nil
			case "no":
				// A controller can remain off/soft-blocked after reboot: the rfkill
				// daemon can restore this state even though BlueZ is running.
				if err := m.requestBluetoothRecovery(ctx); err != nil {
					return fmt.Errorf("Bluetooth adapter is not powered; automatic recovery failed: %w", err)
				}
				m.invalidateBluetoothCache()
				return nil
			default:
				lastErr = errors.New("Bluetooth controller was not found or did not report its power state")
			}
		}
		if attempt == 4 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	return lastErr
}

// The system-agent is the only process allowed to alter rfkill sysfs state.
// Do not use sudo from the unprivileged MuPiBox server.
func (m *Manager) requestBluetoothRecovery(ctx context.Context) error {
	dialer := net.Dialer{Timeout: 4 * time.Second}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	deadline := time.Now().Add(19 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err = connection.SetDeadline(deadline); err != nil {
		return err
	}
	if err = json.NewEncoder(connection).Encode(map[string]string{"action": "bluetooth-recover"}); err != nil {
		return err
	}
	var reply struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&reply); err != nil {
		return err
	}
	if !reply.OK {
		if reply.Error == "" {
			reply.Error = "the system agent rejected Bluetooth recovery"
		}
		return errors.New(reply.Error)
	}
	return nil
}
