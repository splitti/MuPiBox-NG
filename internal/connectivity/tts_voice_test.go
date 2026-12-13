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

func runFakeTTSAgent(t *testing.T, response map[string]any) (*Manager, chan map[string]any) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(response)
	}()
	return &Manager{AgentSocket: socket}, received
}

func TestInstallTTSVoiceUsesSystemAgent(t *testing.T) {
	manager, received := runFakeTTSAgent(t, map[string]any{"ok": true, "changed": true})
	changed, err := manager.InstallTTSVoice(context.Background(), "de-DE-kerstin-low")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	req := <-received
	if req["action"] != "tts-voice-install" || req["voice_id"] != "de-DE-kerstin-low" {
		t.Fatalf("unexpected request: %#v", req)
	}
}

func TestRemoveTTSVoiceUsesSystemAgent(t *testing.T) {
	manager, received := runFakeTTSAgent(t, map[string]any{"ok": true, "changed": true})
	changed, err := manager.RemoveTTSVoice(context.Background(), "de-DE-kerstin-low")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	req := <-received
	if req["action"] != "tts-voice-remove" || req["voice_id"] != "de-DE-kerstin-low" {
		t.Fatalf("unexpected request: %#v", req)
	}
}
