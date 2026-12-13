package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDirectTIDALUIAbsent(t *testing.T) {
	r := httptest.NewRecorder()
	Handler().ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/admin/index.html", nil))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	if strings.Contains(r.Body.String(), "tidal-experimental-setup") || strings.Contains(r.Body.String(), "tidal-experimental.js") {
		t.Fatal("removed provider UI exposed")
	}
}
