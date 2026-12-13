package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSDControllerSetRequiresProtectedAdmin(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	endpoint := "/api/admin/system/sd-controller"
	verify := func(cookie *http.Cookie, want int) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPut, endpoint, strings.NewReader(`{"disabled":true}`))
		request.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			request.AddCookie(cookie)
		}
		record := httptest.NewRecorder()
		handler.ServeHTTP(record, request)
		if record.Code != want {
			t.Fatalf("expected %d got %d: %s", want, record.Code, record.Body.String())
		}
	}
	verify(nil, http.StatusConflict)
	cookie := adminSessionForTest(t, handler)
	verify(nil, http.StatusUnauthorized)
	// With auth but no privileged agent installed, the operation must be
	// unavailable rather than silently reporting a successful firmware write.
	verify(cookie, http.StatusServiceUnavailable)
}

func TestSDControllerReadRequiresSessionOncePasswordProtected(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	cookie := adminSessionForTest(t, handler)
	for _, tt := range []struct {
		name   string
		cookie *http.Cookie
		want   int
	}{
		{"unauthenticated", nil, http.StatusUnauthorized},
		{"authenticated no agent", cookie, http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/admin/system/sd-controller", nil)
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("unexpected %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
