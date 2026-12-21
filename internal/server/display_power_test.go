package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/connectivity"
)

func TestPanelMissingOnlyForASilentLonelyDSIPanel(t *testing.T) {
	dsi := displayConnectorStatus{ID: "DSI-1", Connected: true}
	hdmi := displayConnectorStatus{ID: "HDMI-A-1", Connected: true}
	hdmiOff := displayConnectorStatus{ID: "HDMI-A-1"}
	write := "write /sys/class/backlight/x/brightness: "
	for name, c := range map[string]struct {
		err        string
		connectors []displayConnectorStatus
		want       bool
	}{
		"no answer on the bus":        {write + "input/output error", []displayConnectorStatus{dsi, hdmiOff}, true},
		"no acknowledge":              {write + "remote I/O error", []displayConnectorStatus{dsi}, true},
		"no device at the address":    {write + "no such device or address", []displayConnectorStatus{dsi}, true},
		"a monitor is connected too":  {write + "input/output error", []displayConnectorStatus{hdmi, dsi}, false},
		"only a monitor is connected": {write + "input/output error", []displayConnectorStatus{hdmi}, false},
		"no output known":             {write + "input/output error", nil, false},
		"agent gone":                  {"system agent unavailable: dial unix: connection refused", []displayConnectorStatus{dsi}, false},
		"not permitted":               {write + "permission denied", []displayConnectorStatus{dsi}, false},
		"agent too slow":              {"read unix: i/o timeout", []displayConnectorStatus{dsi}, false},
	} {
		if got := panelMissing(errors.New(c.err), c.connectors); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestDisplayBacklightFailureNamesTheErrorAndThePanel(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// Closing before the request was read breaks the caller's write.
			_, _ = bufio.NewReader(conn).ReadBytes('\n')
			_, _ = conn.Write([]byte(`{"ok":false,"error":"write brightness: input/output error"}` + "\n"))
			_ = conn.Close()
		}
	}()
	api := &API{Connectivity: &connectivity.Manager{AgentSocket: socket}}
	mux := http.NewServeMux()
	api.registerDisplayPowerRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/ui/display/backlight", strings.NewReader(`{"power":"on","brightness":80}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var answer struct {
		Error        string `json:"error"`
		PanelMissing *bool  `json:"panel_missing"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusBadGateway || answer.Error != "write brightness: input/output error" || answer.PanelMissing == nil {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDisplayBacklightRouteIsLocalOnly(t *testing.T) {
	api := &API{}
	mux := http.NewServeMux()
	api.registerDisplayPowerRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/ui/display/backlight", strings.NewReader(`{"power":"off","brightness":80}`))
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDisplayBacklightRouteValidatesInputBeforeHardware(t *testing.T) {
	api := &API{}
	mux := http.NewServeMux()
	api.registerDisplayPowerRoutes(mux)

	for _, body := range []string{
		`{"power":"sleep","brightness":80}`,
		`{"power":"on","brightness":0}`,
		`{"power":"off","brightness":101}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/ui/display/backlight", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d response=%s", body, w.Code, w.Body.String())
		}
	}
}

func TestIlluminationRouteIsLocalOnlyAndValidatesBrightness(t *testing.T) {
	api := &API{}
	mux := http.NewServeMux()
	api.registerDisplayPowerRoutes(mux)

	remote := httptest.NewRequest(http.MethodPost, "/api/ui/illumination", strings.NewReader(`{"brightness":20}`))
	remote.RemoteAddr = "192.0.2.10:12345"
	remote.Header.Set("Content-Type", "application/json")
	remoteW := httptest.NewRecorder()
	mux.ServeHTTP(remoteW, remote)
	if remoteW.Code != http.StatusForbidden {
		t.Fatalf("remote status=%d body=%s", remoteW.Code, remoteW.Body.String())
	}

	invalid := httptest.NewRequest(http.MethodPost, "/api/ui/illumination", strings.NewReader(`{"brightness":101}`))
	invalid.RemoteAddr = "127.0.0.1:12345"
	invalid.Header.Set("Content-Type", "application/json")
	invalidW := httptest.NewRecorder()
	mux.ServeHTTP(invalidW, invalid)
	if invalidW.Code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d body=%s", invalidW.Code, invalidW.Body.String())
	}

	okReq := httptest.NewRequest(http.MethodPost, "/api/ui/illumination", strings.NewReader(`{"brightness":0}`))
	okReq.RemoteAddr = "127.0.0.1:12345"
	okReq.Header.Set("Content-Type", "application/json")
	okW := httptest.NewRecorder()
	mux.ServeHTTP(okW, okReq)
	if okW.Code != http.StatusOK || !strings.Contains(okW.Body.String(), `"hardware_available":false`) {
		t.Fatalf("no-hardware status=%d body=%s", okW.Code, okW.Body.String())
	}
}
