package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHAV1NewRoutesRejectUnauthenticatedClients(t *testing.T) {
	a := &API{}
	mux := http.NewServeMux()
	a.registerHomeAssistantV1Routes(mux)
	for _, item := range []struct{ method, path string }{
		{"POST", "/api/ha/v1/message"},
		{"POST", "/api/ha/v1/speak"},
		{"GET", "/api/ha/v1/outputs"},
		{"POST", "/api/ha/v1/outputs/select"},
		{"GET", "/api/ha/v1/screenshot"},
	} {
		req := httptest.NewRequest(item.method, item.path, nil)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusUpgradeRequired {
			t.Errorf("%s %s returned %d without TLS", item.method, item.path, res.Code)
		}
	}
}
