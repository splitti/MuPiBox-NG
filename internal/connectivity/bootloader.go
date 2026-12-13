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

// BootloaderStatus describes the boot order kept in the EEPROM of a
// Raspberry Pi 4/400/CM4/5 (see cmd/mupibox-system-agent/bootloader.go).
type BootloaderStatus struct {
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
	Model      string `json:"model,omitempty"`
	BootDevice string `json:"boot_device"`
	BootOrder  string `json:"boot_order,omitempty"`
	Order      string `json:"order"`
	Pending    bool   `json:"pending"`
	PendingFor string `json:"pending_for,omitempty"`
}

type agentResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Data    string `json:"data"`
	Changed bool   `json:"changed"`
}

// agentCall sends one request to the system agent and waits up to deadline.
func (m *Manager) agentCall(ctx context.Context, payload any, deadline time.Duration) (agentResult, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return agentResult{}, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(deadline))
	if err = json.NewEncoder(connection).Encode(payload); err != nil {
		return agentResult{}, err
	}
	var result agentResult
	if err = json.NewDecoder(connection).Decode(&result); err != nil {
		return agentResult{}, fmt.Errorf("system agent response: %w", err)
	}
	if !result.OK {
		if strings.TrimSpace(result.Error) == "" {
			result.Error = "system agent request failed"
		}
		return result, errors.New(result.Error)
	}
	return result, nil
}

func decodeBootloaderStatus(data string) (BootloaderStatus, error) {
	var status BootloaderStatus
	if err := json.Unmarshal([]byte(data), &status); err != nil {
		return status, fmt.Errorf("decode bootloader status: %w", err)
	}
	return status, nil
}

func (m *Manager) BootloaderStatus(ctx context.Context) (BootloaderStatus, error) {
	result, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "bootloader-status"}, 15*time.Second)
	if err != nil {
		return BootloaderStatus{}, err
	}
	return decodeBootloaderStatus(result.Data)
}

// SetBootOrder stages "sd-first" or "usb-first"; the bootloader writes it
// during the next reboot. Building the EEPROM image takes several seconds.
func (m *Manager) SetBootOrder(ctx context.Context, order string) (BootloaderStatus, bool, error) {
	result, err := m.agentCall(ctx, struct {
		Action    string `json:"action"`
		BootOrder string `json:"boot_order"`
	}{Action: "bootloader-boot-order", BootOrder: order}, 100*time.Second)
	if err != nil {
		return BootloaderStatus{}, false, err
	}
	status, err := decodeBootloaderStatus(result.Data)
	return status, result.Changed, err
}
