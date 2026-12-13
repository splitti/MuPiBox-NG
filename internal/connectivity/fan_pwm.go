package connectivity

import (
	"context"
	"encoding/json"
	"fmt"
)

type FanPWMResult struct {
	Changed    bool   `json:"changed"`
	ConfigPath string `json:"config_path"`
}

func (m *Manager) ConfigureFanPWM(ctx context.Context, fanPin int) (FanPWMResult, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
		Pin    int    `json:"pin"`
	}{Action: "fan-pwm-configure", Pin: fanPin})
	if err != nil {
		return FanPWMResult{}, err
	}
	var result FanPWMResult
	if response.Data == "" {
		return result, fmt.Errorf("system agent did not return fan PWM status")
	}
	if err := json.Unmarshal([]byte(response.Data), &result); err != nil {
		return result, fmt.Errorf("invalid fan PWM status: %w", err)
	}
	return result, nil
}

// DisableFanPWM removes only the MuPiBox-owned firmware overlay block.
// Manual, external PWM overlays are deliberately not removable via this API.
func (m *Manager) DisableFanPWM(ctx context.Context) (FanPWMResult, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "fan-pwm-remove"})
	if err != nil {
		return FanPWMResult{}, err
	}
	var result FanPWMResult
	if response.Data == "" {
		return result, fmt.Errorf("system agent did not return PWM removal status")
	}
	if err := json.Unmarshal([]byte(response.Data), &result); err != nil {
		return result, fmt.Errorf("invalid PWM removal status: %w", err)
	}
	return result, nil
}
