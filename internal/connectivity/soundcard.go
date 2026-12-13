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

type SoundCardOption struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	AutoDetected   bool   `json:"auto_detected,omitempty"`
	RequiresReboot bool   `json:"requires_reboot"`
}

type SoundCardStatus struct {
	Current string            `json:"current"`
	Options []SoundCardOption `json:"options"`
}

func (m *Manager) DietPiSoundCards(ctx context.Context) (SoundCardStatus, error) {
	return m.soundCardRequest(ctx, "dietpi-soundcards", "")
}

func (m *Manager) SetDietPiSoundCard(ctx context.Context, id string) (SoundCardStatus, bool, error) {
	status, changed, err := m.soundCardRequestChanged(ctx, "dietpi-soundcard", strings.TrimSpace(id))
	return status, changed, err
}

func (m *Manager) soundCardRequest(ctx context.Context, action, id string) (SoundCardStatus, error) {
	status, _, err := m.soundCardRequestChanged(ctx, action, id)
	return status, err
}

func (m *Manager) soundCardRequestChanged(ctx context.Context, action, id string) (SoundCardStatus, bool, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return SoundCardStatus{}, false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(125 * time.Second))
	request := struct {
		Action    string `json:"action"`
		SoundCard string `json:"sound_card,omitempty"`
	}{Action: action, SoundCard: id}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return SoundCardStatus{}, false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Data    string `json:"data"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return SoundCardStatus{}, false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "DietPi sound-card operation failed"
		}
		return SoundCardStatus{}, false, errors.New(response.Error)
	}
	var status SoundCardStatus
	if err = json.Unmarshal([]byte(response.Data), &status); err != nil {
		return SoundCardStatus{}, false, fmt.Errorf("decode DietPi sound-card status: %w", err)
	}
	return status, response.Changed, nil
}
