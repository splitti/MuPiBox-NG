package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublicBuildTIDALRemainsDisabled(t *testing.T) {
	t.Setenv("MUPIBOX_TIDAL_EXPERIMENTAL", "1")
	api := &API{}
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/admin/tidal/status", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	var state map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state["available"] != false || state["authenticated"] != false {
		t.Fatalf("public TIDAL bridge must be unavailable: %#v", state)
	}
	response = httptest.NewRecorder()
	api.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/admin/tidal/login/start", nil))
	if response.Code != http.StatusNotFound && response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unapproved login endpoint was exposed: HTTP %d", response.Code)
	}
}
