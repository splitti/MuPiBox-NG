package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

type DisplayBacklightDeviceStatus struct {
	Name              string `json:"name"`
	MaxBrightness     int    `json:"max_brightness"`
	ActualBrightness  int    `json:"actual_brightness"`
	BrightnessPercent int    `json:"brightness_percent"`
	PowerControl      bool   `json:"power_control"`
	PoweredOff        bool   `json:"powered_off"`
}

type DisplayBacklightStatus struct {
	HardwareAvailable bool                           `json:"hardware_available"`
	RequestedPower    string                         `json:"requested_power"`
	RequestedPercent  int                            `json:"requested_brightness_percent"`
	Devices           []DisplayBacklightDeviceStatus `json:"devices"`
}

func (m *Manager) SetDisplayBacklight(ctx context.Context, power string, brightnessPercent int) (DisplayBacklightStatus, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return DisplayBacklightStatus{}, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(3 * time.Second))

	request := struct {
		Action            string `json:"action"`
		DisplayPower      string `json:"display_power"`
		DisplayBrightness int    `json:"display_brightness"`
	}{
		Action: "display-backlight", DisplayPower: power, DisplayBrightness: brightnessPercent,
	}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return DisplayBacklightStatus{}, err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return DisplayBacklightStatus{}, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "display backlight operation failed"
		}
		return DisplayBacklightStatus{}, errors.New(response.Error)
	}
	var status DisplayBacklightStatus
	if response.Data != "" {
		if err = json.Unmarshal([]byte(response.Data), &status); err != nil {
			return DisplayBacklightStatus{}, fmt.Errorf("decode display backlight status: %w", err)
		}
	}
	return status, nil
}
