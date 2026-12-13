package connectivity

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
)

func TestPluginPrerequisiteActionsUseOnlyAllowlistedAgentOperations(t *testing.T) {
	tests := []struct {
		name, action string
		call         func(*Manager) error
	}{
		{"webengine", "plugin-webengine-install", func(m *Manager) error { return m.InstallPluginWebEngine(context.Background()) }},
		{"camera", "plugin-camera-permissions", func(m *Manager) error { return m.RepairPluginCameraPermissions(context.Background()) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "agent.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			actual := make(chan map[string]any, 1)
			go func() {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					return
				}
				defer conn.Close()
				var req map[string]any
				if json.NewDecoder(conn).Decode(&req) != nil {
					return
				}
				actual <- req
				_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
			}()
			manager := &Manager{AgentSocket: socket}
			if err := tc.call(manager); err != nil {
				t.Fatal(err)
			}
			request := <-actual
			if len(request) != 1 || request["action"] != tc.action {
				t.Fatalf("unexpected privileged request: %#v", request)
			}
		})
	}
}
