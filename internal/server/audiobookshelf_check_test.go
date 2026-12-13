package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAudiobookshelfCheckAdminAuthentication(t *testing.T) {
	a, _ := newUpdateTestAPI(t)
	h := a.Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/audiobookshelf/check", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("unprotected: %d", rec.Code)
	}
	session := adminSessionForTest(t, h)
	req = httptest.NewRequest(http.MethodPost, "/api/admin/audiobookshelf/check", strings.NewReader("{}"))
	req.AddCookie(session)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("missing origin: %d", rec.Code)
	}
}
