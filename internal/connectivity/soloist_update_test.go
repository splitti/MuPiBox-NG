package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSoloistActionsUseSystemAgent(t *testing.T) {
	for want, call := range map[string]func(*Manager) error{
		"soloist-update":  func(m *Manager) error { return m.TriggerSoloistUpdate(context.Background()) },
		"soloist-restart": func(m *Manager) error { return m.RestartSoloist(context.Background()) },
	} {
		socket := filepath.Join(t.TempDir(), "agent.sock")
		listener, err := net.Listen("unix", socket)
		if errors.Is(err, syscall.EPERM) {
			t.Skip("Unix sockets are unavailable in this test sandbox")
		}
		if err != nil {
			t.Fatal(err)
		}

		actions := make(chan string, 1)
		go func() {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			defer connection.Close()
			var request map[string]any
			_ = json.NewDecoder(connection).Decode(&request)
			action, _ := request["action"].(string)
			actions <- action
			_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
		}()

		manager := &Manager{AgentSocket: socket}
		if err := call(manager); err != nil {
			t.Fatal(err)
		}
		if got := <-actions; got != want {
			t.Fatalf("action=%q want %s", got, want)
		}
		listener.Close()
	}
}
