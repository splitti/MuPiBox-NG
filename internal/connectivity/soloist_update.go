package connectivity

import "context"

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
