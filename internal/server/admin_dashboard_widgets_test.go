package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminDashboardWidgetsAPI(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	call := func(method, body string) (int, []byte) {
		t.Helper()
		request := httptest.NewRequest(method, "/api/admin/dashboard/widgets", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(session)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code, response.Body.Bytes()
	}
	status, body := call(http.MethodGet, "")
	if status != http.StatusOK {
		t.Fatalf("get status %d: %s", status, body)
	}
	var original struct{ Controls, Health []string }
	if err := json.Unmarshal(body, &original); err != nil {
		t.Fatal(err)
	}
	if len(original.Controls) != 3 || len(original.Health) != 4 {
		t.Fatalf("unexpected defaults: %+v", original)
	}
	input := `{"controls":["volume","playback"],"health":["power","system"]}`
	status, body = call(http.MethodPut, input)
	if status != http.StatusOK {
		t.Fatalf("save %d: %s", status, body)
	}
	status, body = call(http.MethodGet, "")
	if status != http.StatusOK || !strings.Contains(string(body), `"controls":["volume","playback"]`) {
		t.Fatalf("layout not persisted: %d %s", status, body)
	}
	for _, invalid := range []string{
		`{"controls":["volume","volume"],"health":["power"]}`,
		`{"controls":["bogus"],"health":[]}`,
		`{"controls":["volume"]}`,
	} {
		status, body = call(http.MethodPut, invalid)
		if status != http.StatusBadRequest {
			t.Fatalf("invalid layout accepted: %d %s", status, body)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/admin/dashboard/widgets", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated API allowed: %d", response.Code)
	}
}
