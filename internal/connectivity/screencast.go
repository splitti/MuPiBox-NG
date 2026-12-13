package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ScreenCastStatus struct {
	Recording      bool      `json:"recording"`
	StartedAt      time.Time `json:"started_at,omitempty"`
	FileName       string    `json:"file_name,omitempty"`
	Directory      string    `json:"directory"`
	FPS            int       `json:"fps"`
	Error          string    `json:"error,omitempty"`
	FirstFrameAt   time.Time `json:"first_frame_at,omitempty"`
	AudioRequested bool      `json:"audio_requested,omitempty"`
	AudioRecording bool      `json:"audio_recording,omitempty"`
	HasAudio       bool      `json:"has_audio,omitempty"`
	AudioError     string    `json:"audio_error,omitempty"`
}

func decodeScreenCastStatus(response remoteDisplayAgentResponse) (ScreenCastStatus, error) {
	var status ScreenCastStatus
	if strings.TrimSpace(response.Data) == "" {
		return status, errors.New("screencast status missing")
	}
	if err := json.Unmarshal([]byte(response.Data), &status); err != nil {
		return status, fmt.Errorf("decode screencast status: %w", err)
	}
	return status, nil
}

func (m *Manager) StartScreenCast(ctx context.Context) (ScreenCastStatus, error) {
	return m.StartScreenCastRotated(ctx, 0)
}

func (m *Manager) StartScreenCastRotated(ctx context.Context, rotation int) (ScreenCastStatus, error) {
	switch rotation {
	case 0, 90, 180, 270:
	default:
		return ScreenCastStatus{}, errors.New("invalid screencast rotation")
	}
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action          string `json:"action"`
		DisplayRotation int    `json:"display_rotation,omitempty"`
	}{Action: "screencast-start", DisplayRotation: rotation})
	if err != nil {
		return ScreenCastStatus{}, err
	}
	return decodeScreenCastStatus(response)
}

func (m *Manager) StopScreenCast(ctx context.Context) (ScreenCastStatus, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "screencast-stop"})
	if err != nil {
		return ScreenCastStatus{}, err
	}
	return decodeScreenCastStatus(response)
}

func (m *Manager) ScreenCastStatus(ctx context.Context) (ScreenCastStatus, error) {
	response, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "screencast-status"})
	if err != nil {
		return ScreenCastStatus{}, err
	}
	return decodeScreenCastStatus(response)
}
