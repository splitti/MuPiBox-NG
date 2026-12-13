package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mupibox/internal/connectivity"
)

func testScreenCastAgent(t *testing.T) (string, <-chan string) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	actions := make(chan string, 8)
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer connection.Close()
				var request map[string]any
				if json.NewDecoder(connection).Decode(&request) != nil {
					return
				}
				action, _ := request["action"].(string)
				actions <- action
				status := connectivity.ScreenCastStatus{
					Recording: action != "screencast-stop",
					StartedAt: time.Date(2026, 9, 29, 22, 0, 0, 0, time.Local),
					FileName:  "MuPiBox-Screencast-test.mp4",
					Directory: "/srv/mupibox/screencast",
					FPS:       15,
				}
				raw, _ := json.Marshal(status)
				_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "data": string(raw)})
			}()
		}
	}()
	return socket, actions
}

func TestScreenCastRoutesDelegateToSystemAgent(t *testing.T) {
	socket, actions := testScreenCastAgent(t)
	api := &API{Connectivity: &connectivity.Manager{AgentSocket: socket}}
	handler := api.Handler()

	start := httptest.NewRecorder()
	handler.ServeHTTP(start, httptest.NewRequest(http.MethodPost, "/api/admin/screencast/start", nil))
	if start.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", start.Code, start.Body.String())
	}
	var started connectivity.ScreenCastStatus
	if err := json.Unmarshal(start.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if !started.Recording || started.FPS != 15 || started.Directory != "/srv/mupibox/screencast" {
		t.Fatalf("unexpected start status %#v", started)
	}
	if action := <-actions; action != "screencast-start" {
		t.Fatalf("start action=%q", action)
	}

	status := httptest.NewRecorder()
	handler.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/api/admin/screencast", nil))
	if status.Code != http.StatusOK {
		t.Fatalf("status code=%d body=%s", status.Code, status.Body.String())
	}
	if action := <-actions; action != "screencast-status" {
		t.Fatalf("status action=%q", action)
	}

	stop := httptest.NewRecorder()
	handler.ServeHTTP(stop, httptest.NewRequest(http.MethodPost, "/api/admin/screencast/stop", nil))
	if stop.Code != http.StatusOK {
		t.Fatalf("stop status=%d body=%s", stop.Code, stop.Body.String())
	}
	var stopped connectivity.ScreenCastStatus
	if err := json.Unmarshal(stop.Body.Bytes(), &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.Recording || stopped.FPS != 15 {
		t.Fatalf("unexpected stop status %#v", stopped)
	}
	if action := <-actions; action != "screencast-stop" {
		t.Fatalf("stop action=%q", action)
	}
}

func TestScreenCastRequiresSystemAgent(t *testing.T) {
	api := &API{}
	if _, err := api.StartScreenCast(context.Background()); err == nil {
		t.Fatal("start without system agent must fail")
	}
	status := api.StopScreenCast(context.Background())
	if status.Error == "" {
		t.Fatalf("stop without system agent should expose an error: %#v", status)
	}
}

// The normal no-body endpoint remains video-only for older Admin clients.
// When sound is explicitly requested but pw-record is missing, do not start
// a silent recording and claim that it has sound.
func TestScreenCastAudioRequestFailsSafelyWithoutRecorder(t *testing.T) {
	socket, actions := testScreenCastAgent(t)
	api := &API{Connectivity: &connectivity.Manager{AgentSocket: socket}}
	previous := screenCastAudioLookPath
	screenCastAudioLookPath = func(name string) (string, error) {
		if name == "pw-record" {
			return "", errors.New("unavailable")
		}
		return previous(name)
	}
	t.Cleanup(func() { screenCastAudioLookPath = previous })
	request := httptest.NewRequest(http.MethodPost, "/api/admin/screencast/start",
		strings.NewReader(`{"record_audio":true}`))
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "recorder") {
		t.Fatalf("missing PipeWire should fail explicitly: %d %s", response.Code, response.Body.String())
	}
	select {
	case action := <-actions:
		t.Fatalf("audio preflight must not accidentally start video: %s", action)
	default:
	}
	invalid := httptest.NewRequest(http.MethodPost, "/api/admin/screencast/start",
		strings.NewReader(`{"record_audio":true,"allow_microphone":true}`))
	bad := httptest.NewRecorder()
	api.Handler().ServeHTTP(bad, invalid)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown capture setting accepted: %d", bad.Code)
	}
}
