package connectivity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// SDControllerStatus is returned by the restricted Pi host agent. The
// controller can only be disabled if firmware AND root are on the same USB disk.
type SDControllerStatus struct {
	BootID     string `json:"boot_id,omitempty"`
	Supported  bool   `json:"supported"`
	USBRoot    bool   `json:"usb_root"`
	USBBoot    bool   `json:"usb_boot"`
	CanDisable bool   `json:"can_disable"`
	Disabled   bool   `json:"disabled"`
	Managed    bool   `json:"managed"`
	CanRestore bool   `json:"can_restore"`
	BootSource string `json:"boot_source,omitempty"`
	RootSource string `json:"root_source,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (m *Manager) SDControllerStatus(ctx context.Context) (SDControllerStatus, error) {
	result, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "sd-controller-status"}, 10*time.Second)
	if err != nil {
		return SDControllerStatus{}, err
	}
	var status SDControllerStatus
	if err := json.Unmarshal([]byte(result.Data), &status); err != nil {
		return status, fmt.Errorf("invalid SD controller status: %w", err)
	}
	return status, nil
}

func (m *Manager) SetSDControllerDisabled(ctx context.Context, disabled bool) (SDControllerStatus, bool, error) {
	result, err := m.agentCall(ctx, struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "sd-controller-set", Enabled: disabled}, 15*time.Second)
	if err != nil {
		return SDControllerStatus{}, false, err
	}
	var status SDControllerStatus
	if err := json.Unmarshal([]byte(result.Data), &status); err != nil {
		return status, false, fmt.Errorf("invalid SD controller status: %w", err)
	}
	return status, result.Changed, nil
}
