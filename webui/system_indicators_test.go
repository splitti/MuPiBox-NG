package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedSystemIndicatorsInAdminAndPort80(t *testing.T) {
	h := Handler()
	for _, path := range []string{"/admin/", "/library/"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", path, rec.Code)
		}
		html := rec.Body.String()
		for _, marker := range []string{"id=\"mupi-system-indicators\"", "/admin/system-indicators.js", "/admin/system-indicators.css"} {
			if !strings.Contains(html, marker) {
				t.Errorf("GET %s: missing %q", path, marker)
			}
		}
	}
	version := strings.TrimSpace(getTestAdminVersion(t, h))
	admin := httptest.NewRecorder()
	h.ServeHTTP(admin, httptest.NewRequest(http.MethodGet, "/admin/", nil))
	for _, asset := range []string{"system-indicators.js", "system-indicators.css"} {
		if !strings.Contains(admin.Body.String(), "/admin/"+asset+"?v="+version) {
			t.Errorf("%s was not versioned", asset)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/"+asset+"?v="+version, nil))
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Fatalf("shared asset %s missing: %d", asset, rec.Code)
		}
	}
}

func getTestAdminVersion(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/version", nil))
	if rec.Code != 200 {
		t.Fatalf("admin version: %d", rec.Code)
	}
	return rec.Body.String()
}
