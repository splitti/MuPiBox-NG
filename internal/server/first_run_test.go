package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestFirstRunWizardLifecycle(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, RequireAdminPassword: true}
	h := api.Handler()
	call := func(method, path, body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://box.test"+path, strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	assert := func(r *httptest.ResponseRecorder, status int, contains string) {
		t.Helper()
		if r.Code != status || !strings.Contains(r.Body.String(), contains) {
			t.Fatalf("status=%d body=%s want=%d %s", r.Code, r.Body, status, contains)
		}
	}
	assert(call("GET", "/api/admin/first-run", "", "", nil), 428, "")
	response := call("PUT", "/api/admin/password", `{"current_password":"","new_password":"SetupTest2026"}`, "http://box.test", nil)
	assert(response, 200, "")
	var cookie *http.Cookie
	for _, c := range response.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing session")
	}
	assert(call("GET", "/api/admin/first-run", "", "", nil), 401, "")
	assert(call("GET", "/api/admin/first-run", "", "", cookie), 200, `"pending":true`)
	assert(call("PUT", "/api/admin/first-run", `{"state":"dismissed"}`, "http://other.test", cookie), 403, "")
	assert(call("PUT", "/api/admin/first-run", `{"state":"pending"}`, "http://box.test", cookie), 400, "")
	assert(call("PUT", "/api/admin/first-run", `{"state":"dismissed"}`, "http://box.test", cookie), 200, `"pending":false`)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api = &API{Store: db, RequireAdminPassword: true}
	h = api.Handler()
	assert(call("GET", "/api/admin/first-run", "", "", cookie), 200, `"state":"dismissed"`)
	assert(call("PUT", "/api/admin/first-run", `{"state":"completed"}`, "http://box.test", cookie), 200, `"state":"completed"`)
}
