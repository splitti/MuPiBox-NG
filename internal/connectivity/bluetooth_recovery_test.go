package connectivity

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureBluetoothReadyAlreadyPoweredDoesNotContactAgent(t *testing.T) {
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl show": "Controller AA:BB:CC:DD:EE:FF\nPowered: yes\n",
	}}
	manager := &Manager{Runner: r, AgentSocket: filepath.Join(t.TempDir(), "missing.sock")}
	if err := manager.EnsureBluetoothReady(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("unexpected commands: %v", r.calls)
	}
}

func TestEnsureBluetoothReadyCallsPrivilegedRecoveryWhenOff(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		var request struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(c).Decode(&request)
		received <- request.Action
		_ = json.NewEncoder(c).Encode(map[string]any{"ok": true})
	}()
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl show": "Controller AA:BB:CC:DD:EE:FF\nPowered: no\nPowerState: off-blocked\n",
	}}
	manager := &Manager{Runner: r, AgentSocket: socket}
	if err := manager.EnsureBluetoothReady(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case action := <-received:
		if action != "bluetooth-recover" {
			t.Fatalf("unexpected action: %s", action)
		}
	case <-time.After(time.Second):
		t.Fatal("agent did not receive recovery action")
	}
}

func TestEnsureBluetoothReadyDoesNotRecoverMissingController(t *testing.T) {
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{"bluetoothctl show": ""}}
	manager := &Manager{Runner: r, AgentSocket: filepath.Join(t.TempDir(), "not-there.sock")}
	if err := manager.EnsureBluetoothReady(context.Background()); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("bad status handling: %v", err)
	}
}
