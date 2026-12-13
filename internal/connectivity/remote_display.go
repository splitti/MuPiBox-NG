package connectivity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

type RemoteDisplayStatus struct {
	Enabled        bool      `json:"enabled"`
	FrameReady     bool      `json:"frame_ready"`
	TouchAvailable bool      `json:"touch_available"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	FPS            int       `json:"fps"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	Error          string    `json:"error,omitempty"`
}

type remoteDisplayAgentResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	Data  string `json:"data"`
}

func (m *Manager) remoteDisplayRequest(ctx context.Context, payload any) (remoteDisplayAgentResponse, error) {
	return m.remoteDisplayRequestWithTimeout(ctx, payload, 8*time.Second)
}

// Only operations that wait for systemd to finish use a longer deadline;
// all existing socket requests retain their original eight seconds.
func (m *Manager) remoteDisplayRequestWithTimeout(ctx context.Context, payload any, limit time.Duration) (remoteDisplayAgentResponse, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return remoteDisplayAgentResponse{}, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	deadline := time.Now().Add(limit)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = connection.SetDeadline(deadline)
	if err = json.NewEncoder(connection).Encode(payload); err != nil {
		return remoteDisplayAgentResponse{}, err
	}
	var response remoteDisplayAgentResponse
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return remoteDisplayAgentResponse{}, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if strings.TrimSpace(response.Error) == "" {
			response.Error = "remote display request failed"
		}
		return response, errors.New(response.Error)
	}
	return response, nil
}

func decodeRemoteDisplayStatus(response remoteDisplayAgentResponse) (RemoteDisplayStatus, error) {
	var status RemoteDisplayStatus
	if strings.TrimSpace(response.Data) == "" {
		return status, errors.New("remote display status missing")
	}
	if err := json.Unmarshal([]byte(response.Data), &status); err != nil {
		return status, fmt.Errorf("decode remote display status: %w", err)
	}
	return status, nil
}
func (m *Manager) SetRemoteDisplay(ctx context.Context, enabled bool, duration time.Duration) (RemoteDisplayStatus, error) {
	seconds := int(duration / time.Second)
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action          string `json:"action"`
		Enabled         bool   `json:"enabled"`
		DurationSeconds int    `json:"duration_seconds,omitempty"`
	}{
		Action:          "remote-display",
		Enabled:         enabled,
		DurationSeconds: seconds,
	})
	if err != nil {
		return RemoteDisplayStatus{}, err
	}
	return decodeRemoteDisplayStatus(response)
}

func (m *Manager) RemoteDisplayStatus(ctx context.Context) (RemoteDisplayStatus, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "remote-display-status"})
	if err != nil {
		return RemoteDisplayStatus{}, err
	}
	return decodeRemoteDisplayStatus(response)
}
func (m *Manager) RemoteDisplayFrame(ctx context.Context) ([]byte, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "remote-display-frame"})
	if err != nil {
		return nil, err
	}
	frame, err := base64.StdEncoding.DecodeString(response.Data)
	if err != nil {
		return nil, fmt.Errorf("decode remote display frame: %w", err)
	}
	if len(frame) == 0 {
		return nil, errors.New("remote display frame is empty")
	}
	return frame, nil
}

func (m *Manager) RemoteTouch(ctx context.Context, phase string, x, y int) error {
	_, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
		Phase  string `json:"touch_phase"`
		X      int    `json:"touch_x"`
		Y      int    `json:"touch_y"`
	}{
		Action: "remote-touch",
		Phase:  phase,
		X:      x,
		Y:      y,
	})
	return err
}
