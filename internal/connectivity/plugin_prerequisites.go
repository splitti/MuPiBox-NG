package connectivity

import (
	"context"
	"time"
)

// Only these two hard-coded, root-owned systemd units may be started.
// No package name, executable, filesystem path or systemd unit comes from an app.
func (m *Manager) InstallPluginWebEngine(ctx context.Context) error {
	_, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "plugin-webengine-install"}, 10*time.Second)
	return err
}

func (m *Manager) RepairPluginCameraPermissions(ctx context.Context) error {
	_, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "plugin-camera-permissions"}, 10*time.Second)
	return err
}

// InstallGalleryVideo starts the fixed unit that installs the display's video
// runtime, after a parent switched videos on.
func (m *Manager) InstallGalleryVideo(ctx context.Context) error {
	_, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "gallery-video-install"}, 10*time.Second)
	return err
}
