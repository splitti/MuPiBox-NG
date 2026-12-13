package server

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHomeAssistantV1HealthIsMinimal(t *testing.T) {
	mux := http.NewServeMux()
	(&API{}).registerHomeAssistantV1Routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/ha/v1/health", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("health: HTTP %d", w.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true || got["api_version"] != float64(1) || len(got) != 2 {
		t.Fatalf("unexpected health response: %#v", got)
	}
	for _, path := range []string{"/api/ha/v1/info", "/api/ha/v1/state", "/api/ha/v1/control", "/api/ha/v1/pair/start", "/api/ha/v1/pair/confirm"} {
		probe := httptest.NewRecorder()
		mux.ServeHTTP(probe, httptest.NewRequest(func() string {
			if path == "/api/ha/v1/control" || path == "/api/ha/v1/pair/start" || path == "/api/ha/v1/pair/confirm" {
				return http.MethodPost
			}
			return http.MethodGet
		}(), path, nil))
		if probe.Code != http.StatusUpgradeRequired {
			t.Fatalf("v1 route %s missing HTTPS guard: HTTP %d", path, probe.Code)
		}
	}
}

func TestHomeAssistantV1UnpairedTLSFailsClosed(t *testing.T) {
	mux := http.NewServeMux()
	(&API{}).registerHomeAssistantV1Routes(mux)
	for _, path := range []string{"/api/ha/v1/info", "/api/ha/v1/state", "/api/ha/v1/control", "/api/ha/v1/pair/start", "/api/ha/v1/pair/confirm"} {
		method := http.MethodGet
		if path == "/api/ha/v1/control" || path == "/api/ha/v1/pair/start" || path == "/api/ha/v1/pair/confirm" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, path, nil)
		req.TLS = &tls.ConnectionState{}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unpaired TLS route %s returned %d", path, w.Code)
		}
	}
}
