package connectivity

import (
	"context"
	"time"
)

// SetSpotifyServices applies the saved policy to the optional Connect services.
func (m *Manager) SetSpotifyServices(ctx context.Context, enabled bool) error {
	_, err := m.remoteDisplayRequestWithTimeout(ctx, struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "spotify-services", Enabled: enabled}, 25*time.Second)
	return err
}

func (m *Manager) TriggerSoloistUpdate(ctx context.Context) error {
	_, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "soloist-update"})
	return err
}

// RestartSoloist asks the system agent to restart a running Soloist, which
// is the only way to make it log in again (see spotify.SoloistLoginRecovery).
func (m *Manager) RestartSoloist(ctx context.Context) error {
	_, err := m.remoteDisplayRequest(ctx, struct {
		Action string `json:"action"`
	}{Action: "soloist-restart"})
	return err
}
