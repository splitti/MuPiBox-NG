package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminDashboardFavoritesAPI(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	get := func() []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/dashboard/favorites", nil)
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET %d: %s", rec.Code, rec.Body)
		}
		var v struct {
			Routes []string `json:"routes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Routes
	}
	if len(get()) != 0 {
		t.Fatal("fresh dashboard must be empty")
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"routes":["box/theme","maintenance/updates"]}`, 200},
		{`{"routes":["box/theme","box/theme"]}`, 400},
		{`{"routes":["../private"]}`, 400},
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/admin/dashboard/favorites", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: got %d, want %d, body %s", tc.body, rec.Code, tc.want, rec.Body)
		}
	}
	routes := get()
	if len(routes) != 2 || routes[0] != "box/theme" {
		t.Fatalf("lost persisted favorites: %v", routes)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/admin/dashboard/favorites", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated favorites response %d", rec.Code)
	}
}

func TestAdminExpertModePersistence(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	check := func(method, body string, authenticated bool, status int, response string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/admin/expert-mode", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authenticated {
			req.AddCookie(session)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status || (response != "" && !strings.Contains(rec.Body.String(), response)) {
			t.Fatalf("%s %s: %d %s", method, body, rec.Code, rec.Body)
		}
	}
	check("GET", "", true, 200, `"enabled":null`)
	check("POST", `{"enabled":true}`, true, 200, `"enabled":true`)
	check("GET", "", true, 200, `"enabled":true`)
	check("POST", `{"enabled":false}`, true, 200, `"enabled":true`)
	check("PUT", `{"enabled":false}`, true, 200, `"enabled":false`)
	check("POST", `{"enabled":true}`, true, 200, `"enabled":false`)
	check("GET", "", true, 200, `"enabled":false`)
	check("PUT", `{}`, true, 400, "")
	check("PUT", `{"enabled":null}`, true, 400, "")
	check("PUT", `{"enabled":true}`, false, 401, "")
	check("POST", `{"enabled":true}`, false, 401, "")
	check("GET", "", false, 401, "")
	check("GET", "", true, 200, `"enabled":false`)
}
