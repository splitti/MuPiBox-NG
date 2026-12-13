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

func TestScreenCastRequestsUseSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	actions := make(chan string, 3)
	go func() {
		for i := 0; i < 3; i++ {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			var request map[string]any
			_ = json.NewDecoder(connection).Decode(&request)
			action, _ := request["action"].(string)
			actions <- action
			recording := action != "screencast-stop"
			raw, _ := json.Marshal(ScreenCastStatus{
				Recording: recording,
				FileName:  "recording.mp4",
				Directory: "/srv/mupibox/screencast",
				FPS:       15,
			})
			_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "data": string(raw)})
			_ = connection.Close()
		}
	}()

	manager := &Manager{AgentSocket: socket}
	if status, err := manager.StartScreenCast(context.Background()); err != nil || !status.Recording || status.FPS != 15 {
		t.Fatalf("start status=%#v err=%v", status, err)
	}
	if status, err := manager.ScreenCastStatus(context.Background()); err != nil || !status.Recording {
		t.Fatalf("status=%#v err=%v", status, err)
	}
	if status, err := manager.StopScreenCast(context.Background()); err != nil || status.Recording {
		t.Fatalf("stop status=%#v err=%v", status, err)
	}

	for _, want := range []string{"screencast-start", "screencast-status", "screencast-stop"} {
		if got := <-actions; got != want {
			t.Fatalf("action=%q want %q", got, want)
		}
	}
}
