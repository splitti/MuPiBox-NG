package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"mupibox/internal/bootconfig"
)

type DisplayProfileResult struct {
	ProfileID  string                  `json:"profile_id"`
	DSI0       bool                    `json:"dsi0"`
	ConfigPath string                  `json:"config_path"`
	Lines      []bootconfig.LineStatus `json:"lines"`
	Conflicts  []bootconfig.LineStatus `json:"conflicts"`
}

func (m *Manager) ApplyDisplayProfile(ctx context.Context, profileID string, dsi0 bool) (DisplayProfileResult, bool, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return DisplayProfileResult{}, false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))

	request := struct {
		Action         string `json:"action"`
		DisplayProfile string `json:"display_profile"`
		DisplayDSI0    bool   `json:"display_dsi0"`
	}{Action: "display-profile", DisplayProfile: profileID, DisplayDSI0: dsi0}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return DisplayProfileResult{}, false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Data    string `json:"data"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return DisplayProfileResult{}, false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "display profile configuration failed"
		}
		return DisplayProfileResult{}, false, errors.New(response.Error)
	}
	var result DisplayProfileResult
	if err = json.Unmarshal([]byte(response.Data), &result); err != nil {
		return DisplayProfileResult{}, false, fmt.Errorf("decode display profile status: %w", err)
	}
	return result, response.Changed, nil
}

func (m *Manager) ApplyDietPiDisplay(ctx context.Context, connector, mode string, rotation int, enabled bool) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(35 * time.Second))

	request := struct {
		Action           string `json:"action"`
		DisplayConnector string `json:"display_connector"`
		DisplayMode      string `json:"display_mode"`
		DisplayRotation  int    `json:"display_rotation"`
		DisplayEnabled   bool   `json:"display_enabled"`
	}{
		Action: "dietpi-display", DisplayConnector: connector, DisplayMode: mode,
		DisplayRotation: rotation, DisplayEnabled: enabled,
	}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "DietPi display configuration failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// ApplyTouchRotation changes only the DSI touchscreen axis inversion in the
// device-tree overlay. It never rotates the rendered picture.
// SetWaveshare43Touch switches the opt-in userspace touch driver for the
// Waveshare 4.3" DSI panel; the agent remembers the choice for the next boot
// and reports what it did.
func (m *Manager) SetWaveshare43Touch(ctx context.Context, enabled bool) (bool, string, error) {
	result, err := m.agentCall(ctx, struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "waveshare43-touch", Enabled: enabled}, 25*time.Second)
	var data struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal([]byte(result.Data), &data)
	return result.Changed, data.Status, err
}

func (m *Manager) ApplyTouchRotation(ctx context.Context, angle int) (bool, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	request := struct {
		Action          string `json:"action"`
		DisplayRotation int    `json:"display_rotation"`
	}{Action: "display-touch-rotation", DisplayRotation: angle}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
	}
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "touch rotation configuration failed"
		}
		return false, errors.New(response.Error)
	}
	return response.Changed, nil
}
