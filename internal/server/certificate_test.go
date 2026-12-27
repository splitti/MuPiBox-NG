package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/connectivity"
)

func TestCertificateRoutesProtectAndPassOn(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	asked := make(chan map[string]any, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var in map[string]any
			_ = json.NewDecoder(conn).Decode(&in)
			asked <- in
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "data": `{"available":true,"configured":true,"fqdn":"mupibox.example.org","stored_credentials":["token"]}`})
			conn.Close()
		}
	}()
	db := systemPasswordTestStore(t)
	a := &API{Store: db, Connectivity: &connectivity.Manager{AgentSocket: socket}}
	h := a.Handler()
	const settings = `{"fqdn":"mupibox.example.org","provider":"desec","terms_accepted":true,"credentials":{"token":"geheim-1234"}}`
	call := func(method, url, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	const base = "https://mupibox.local" + certificatePath
	if w := call("PUT", base, settings, nil); w.Code != http.StatusConflict {
		t.Fatalf("box without a password: %d", w.Code)
	}
	hash, _ := hashAdminPassword("admin-password-123")
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if w := call(method, base, settings, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without login: %d", method, w.Code)
		}
	}
	var cookie *http.Cookie
	for _, c := range call("POST", "/api/admin/login", `{"password":"admin-password-123"}`, nil).Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	plain := "http://mupibox.local" + certificatePath
	for method, url := range map[string]string{"PUT": plain, "DELETE": plain, "POST": plain + "/test"} {
		if w := call(method, url, settings, cookie); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "geheim") {
			t.Fatalf("%s without encryption: %d %s", method, w.Code, w.Body)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("a refused request reached the agent: %v", <-asked)
	}
	if w := call("PUT", base, `{"credentials":{"token":["geheim-1234"]}}`, cookie); w.Code != 400 || strings.Contains(w.Body.String(), "geheim") {
		t.Fatalf("invalid input: %d %s", w.Code, w.Body)
	}
	for _, step := range []struct{ method, url, body, action string }{
		{"GET", plain, "", "certificate-status"},
		{"PUT", base, settings, "certificate-update"},
		{"POST", base + "/test", "{}", "certificate-test"},
		{"POST", base + "/enabled", `{"enabled":true}`, "certificate-enable"},
		{"DELETE", base, "", "certificate-remove"},
	} {
		w := call(step.method, step.url, step.body, cookie)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "geheim") || !strings.Contains(w.Body.String(), `"stored_credentials":["token"]`) {
			t.Fatalf("%s: %d %s", step.action, w.Code, w.Body)
		}
		in := <-asked
		if in["action"] != step.action || (step.action == "certificate-enable") != (in["enabled"] == true) || (step.action == "certificate-update") != (in["certificate_settings"] != nil) {
			t.Fatalf("%s: agent got %v", step.action, in)
		}
	}
	if w := call("POST", base+"/enabled", `{}`, cookie); w.Code != 400 {
		t.Fatalf("missing value: %d", w.Code)
	}
}
