package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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
