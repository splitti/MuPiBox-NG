package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// wifiTestAgent answers like the system agent and keeps what it was asked for.
func wifiTestAgent(t *testing.T) (*connectivity.Manager, func() []string) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var mu sync.Mutex
	var asked []string
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			var in struct{ Action string }
			_ = json.NewDecoder(c).Decode(&in)
			mu.Lock()
			asked = append(asked, in.Action)
			mu.Unlock()
			_ = json.NewEncoder(c).Encode(map[string]any{"ok": true})
			c.Close()
		}
	}()
	return &connectivity.Manager{AgentSocket: socket}, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
}

// NG#156: with a dead Wi-Fi chip the status reads never come back. The display
// keeps getting answers and the restart from its menu still reaches the agent.
func TestHangingWiFiReadKeepsStatusAndRestartUsable(t *testing.T) {
	hang := make(chan struct{}) // never closed while the test runs
	hostStatus.mu.Lock()
	hostStatus.running = hang
	hostStatus.mu.Unlock()
	hostSSID.mu.Lock()
	hostSSID.running = hang
	hostSSID.mu.Unlock()
	t.Cleanup(func() {
		hostStatus.mu.Lock()
		hostStatus.running = nil
		hostStatus.mu.Unlock()
		hostSSID.mu.Lock()
		hostSSID.running = nil
		hostSSID.mu.Unlock()
	})
	manager, asked := wifiTestAgent(t)
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), Connectivity: manager}
	mux := http.NewServeMux()
	a.registerSystemRoutes(mux)

	start := time.Now()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.currentSystemStatus()
			a.uiIndicators(context.Background())
			readWirelessSSID(context.Background(), "wlan0")
		}()
	}
	wg.Wait()
	if took := time.Since(start); took > 4*time.Second {
		t.Fatal("status answers waited for the hanging read:", took)
	}

	start = time.Now()
	request := httptest.NewRequest(http.MethodPost, "/api/admin/system/power", strings.NewReader(`{"action":"reboot"}`))
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, request)
	// The shutdown sound may play first; there is none here.
	if w.Code != http.StatusAccepted || time.Since(start) > 3*time.Second {
		t.Fatal(w.Code, w.Body, time.Since(start))
	}
	if got := asked(); len(got) != 1 || got[0] != "power" && got[0] != "reboot" {
		t.Fatal("asked:", got)
	}
}

// A box away from home has a working chip and no known network. Nothing about
// that may restart it.
func TestNoKnownNetworkRestartsNothing(t *testing.T) {
	manager, asked := wifiTestAgent(t)
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), Connectivity: manager,
		System: func() SystemStatus { return SystemStatus{} }}
	for range 50 {
		if status := a.currentSystemStatus(); status.Online || status.Internet || status.PoweringOff {
			t.Fatal(status)
		}
		if a.uiIndicators(context.Background()).WiFi.Connected {
			t.Fatal("no network is shown as connected")
		}
	}
	if got := asked(); len(got) != 0 {
		t.Fatal("something was asked of the system agent:", got)
	}
}
