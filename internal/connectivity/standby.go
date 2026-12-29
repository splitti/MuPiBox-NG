package connectivity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// SetPowerKeyMode hands the power button to the MuPiBox backend (standby
// mode) or back to systemd-logind (shut down on press).
func (m *Manager) SetPowerKeyMode(ctx context.Context, standby bool) (bool, error) {
	result, err := m.agentCall(ctx, struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "power-key-mode", Enabled: standby}, 20*time.Second)
	return result.Changed, err
}

// StandbyHost is the host side of standby (see cmd/mupibox-system-agent).
type StandbyHost struct {
	Active            bool
	PerformanceMode   string // restored on wake
	DisplayBrightness int    // restored on wake
	WiFiPowerSave     bool   // restored on wake
	USBWiFiOff        bool   // detach USB Wi-Fi sticks while in standby
	BluetoothOff      bool   // disable Bluetooth only until wake, restoring previous state
	SignalOff         bool   // stop the display signal instead of freezing the UI
}

func (m *Manager) SetStandbyHost(ctx context.Context, host StandbyHost) error {
	_, err := m.agentCall(ctx, struct {
		Action            string `json:"action"`
		Enabled           bool   `json:"enabled"`
		PerformanceMode   string `json:"performance_mode,omitempty"`
		DisplayBrightness int    `json:"display_brightness,omitempty"`
		WiFiPowerSave     bool   `json:"wifi_power_save"`
		USBWiFiOff        bool   `json:"standby_usb_wifi_off,omitempty"`
		BluetoothOff      bool   `json:"standby_bluetooth_off,omitempty"`
		SignalOff         bool   `json:"standby_signal_off,omitempty"`
	}{Action: "standby-host", Enabled: host.Active, PerformanceMode: host.PerformanceMode, DisplayBrightness: host.DisplayBrightness, WiFiPowerSave: host.WiFiPowerSave, USBWiFiOff: host.USBWiFiOff, BluetoothOff: host.BluetoothOff, SignalOff: host.SignalOff}, 25*time.Second)
	return err
}

// RestartUI restarts the touchscreen UI if it is running.
func (m *Manager) RestartUI(ctx context.Context) error {
	_, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "ui-restart"}, 95*time.Second)
	return err
}

// SetDisplaySignal stops the display signal (the UI is stopped and the
// output powered down; panels that stay lit at backlight 0 go dark) or
// brings it back (output on, UI started again).
func (m *Manager) SetDisplaySignal(ctx context.Context, on bool) error {
	_, err := m.agentCall(ctx, struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "display-signal", Enabled: on}, 25*time.Second)
	return err
}

// PowerButtonHost is what only the system agent can see about the power
// button: logind's effective HandlePowerKey and other programs reading the
// key or the GPIO lines.
type PowerButtonHost struct {
	LogindActive   bool   `json:"logind_active"`
	LogindPowerKey string `json:"logind_power_key,omitempty"`
	DropIn         bool   `json:"drop_in"`
	Readers        []struct {
		PID     int    `json:"pid"`
		Command string `json:"command"`
		Unit    string `json:"unit,omitempty"`
		Device  string `json:"device"`
	} `json:"readers"`
}

func (m *Manager) PowerButtonHost(ctx context.Context, event string) (PowerButtonHost, error) {
	var host PowerButtonHost
	result, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
		Target string `json:"target,omitempty"`
	}{Action: "power-button-status", Target: event}, 15*time.Second)
	if err != nil {
		return host, err
	}
	if err := json.Unmarshal([]byte(result.Data), &host); err != nil {
		return host, fmt.Errorf("decode power button status: %w", err)
	}
	return host, nil
}

// Journal returns a redacted journal excerpt of one fixed log source as the
// agent's JSON ({"entries":[...],"persistent":bool,"error":"..."}).
func (m *Manager) Journal(ctx context.Context, source string, lines, boot int, priority string) (json.RawMessage, error) {
	result, err := m.agentCall(ctx, struct {
		Action      string `json:"action"`
		LogSource   string `json:"log_source"`
		LogLines    int    `json:"log_lines"`
		LogBoot     int    `json:"log_boot"`
		LogPriority string `json:"log_priority,omitempty"`
	}{Action: "journal", LogSource: source, LogLines: lines, LogBoot: boot, LogPriority: priority}, 25*time.Second)
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(result.Data)) {
		return nil, fmt.Errorf("invalid journal data")
	}
	return json.RawMessage(result.Data), nil
}

// JournalStorage is the persistent-journal state of the box.
type JournalStorage struct {
	Enabled    bool  `json:"enabled"`
	Persistent bool  `json:"persistent"`
	Linked     bool  `json:"linked"`
	UsageBytes int64 `json:"usage_bytes"`
	LimitBytes int64 `json:"limit_bytes"`
}

// JournalStorage reads the state; with set it first switches the persistent
// journal on or off.
func (m *Manager) JournalStorage(ctx context.Context, set *bool) (JournalStorage, error) {
	var storage JournalStorage
	request := struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled,omitempty"`
	}{Action: "journal-storage-status"}
	timeout := 10 * time.Second
	if set != nil {
		request.Action, request.Enabled, timeout = "journal-storage", *set, 90*time.Second
	}
	result, err := m.agentCall(ctx, request, timeout)
	if err != nil {
		return storage, err
	}
	if err := json.Unmarshal([]byte(result.Data), &storage); err != nil {
		return storage, fmt.Errorf("decode journal storage: %w", err)
	}
	return storage, nil
}
