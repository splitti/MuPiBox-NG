package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminContentSecurityPolicyPermitsOnlySameHostTerminalWebsocket(t *testing.T) {
	api := &API{}
	handler := RejectForeignHosts(api.Handler())
	for _, host := range []string{"192.168.249.85:8090", "mupibox.local:8090", "127.0.0.1:8090"} {
		t.Run(host, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+host+"/admin/", nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			if recorder.Code != 200 {
				t.Fatalf("unexpected admin status %d", recorder.Code)
			}
			policy := recorder.Header().Get("Content-Security-Policy")
			if !strings.Contains(policy, "connect-src 'self' ws://"+host+" wss://"+host+";") {
				t.Fatalf("same-origin websocket incorrectly blocked in CSP: %q", policy)
			}
			if strings.Contains(policy, "ws: ") || strings.Contains(policy, "wss: ") || strings.Contains(policy, "ws://*") {
				t.Fatalf("CSP must never authorize all websocket hosts: %q", policy)
			}
			if !strings.Contains(policy, "frame-ancestors 'none'") {
				t.Fatalf("security policy weakened: %q", policy)
			}
		})
	}
	// A rebinding domain may not be permitted by the outer LAN HTTP handler.
	request := httptest.NewRequest(http.MethodGet, "http://attacker.example/admin/", nil)
	reply := httptest.NewRecorder()
	handler.ServeHTTP(reply, request)
	if reply.Code != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding host unexpectedly allowed: %d", reply.Code)
	}
}

// Configured names and the name of a public certificate need the same.
func TestContentSecurityPolicyPermitsAcceptedNames(t *testing.T) {
	handler := RejectForeignHostsExcept((&API{}).Handler(), func(name string) bool { return name == "mupibox.example.org" }, "box.example.net")
	for host, want := range map[string]string{
		"mupibox.example.org:8444":        "ws://mupibox.example.org:8444 wss://mupibox.example.org:8444;",
		"box.example.net":                 "ws://box.example.net wss://box.example.net;",
		"mupibox.example.org:1;img-src *": "ws://localhost wss://localhost;",
	} {
		r := httptest.NewRequest(http.MethodGet, "https://placeholder/admin/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if policy := w.Header().Get("Content-Security-Policy"); w.Code != 200 || !strings.Contains(policy, "connect-src 'self' "+want) || strings.Contains(policy, "*") {
			t.Errorf("%q: %d %q", host, w.Code, policy)
		}
	}
	// Without the guard in front nothing is accepted.
	r := httptest.NewRequest(http.MethodGet, "https://mupibox.example.org/admin/", nil)
	w := httptest.NewRecorder()
	(&API{}).Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "ws://localhost wss://localhost;") {
		t.Error("unchecked name accepted")
	}
}

func TestWTermOnlyAllowsLocalWasmCompilation(t *testing.T) {
	api := &API{}
	handler := RejectForeignHosts(api.Handler())
	for _, tc := range []struct {
		path      string
		allowWasm bool
	}{
		{"/admin/terminal-wterm.html", true},
		{"/admin/terminal-standalone.html", false},
		{"/admin/", false},
		{"/admin/terminal-wterm.js", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://192.168.249.85:8090"+tc.path, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatalf("%s status %d", tc.path, w.Code)
			}
			policy := w.Header().Get("Content-Security-Policy")
			hasWasm := strings.Contains(policy, "script-src 'self' 'wasm-unsafe-eval'")
			if hasWasm != tc.allowWasm {
				t.Fatalf("wrong WASM CSP permission for %s: %q", tc.path, policy)
			}
			if strings.Contains(policy, "'unsafe-eval'") || strings.Contains(policy, "https://*") || strings.Contains(policy, "ws://*") {
				t.Fatalf("unsafe CSP for %s: %q", tc.path, policy)
			}
			if tc.path == "/admin/terminal-wterm.html" {
				if !strings.Contains(policy, "style-src-elem 'self'; style-src-attr 'unsafe-inline'") {
					t.Fatalf("WTerm ANSI spans require scoped inline style attributes: %q", policy)
				}
				if strings.Contains(policy, "script-src 'self' 'unsafe-inline'") || strings.Contains(policy, "style-src 'unsafe-inline'") {
					t.Fatalf("ANSI exception must not permit inline scripts or all styles: %q", policy)
				}

				if !strings.Contains(policy, "frame-ancestors 'self'") {
					t.Fatalf("wterm must allow only the same-origin embedded terminal: %q", policy)
				}
			} else if strings.Contains(policy, "style-src-attr 'unsafe-inline'") {
				t.Fatalf("WTerm style exception leaked to normal Admin: %q", policy)
			} else if !strings.Contains(policy, "frame-ancestors 'none'") {
				t.Fatalf("regular Admin CSP weakened: %q", policy)
			}
			if !strings.Contains(policy, "connect-src 'self' ws://192.168.249.85:8090 wss://192.168.249.85:8090") {
				t.Fatalf("same-origin websocket accidentally removed from %s", tc.path)
			}
		})
	}
}

func TestMediaLibraryHTTPSImageCSPDoesNotAffectTerminal(t *testing.T) {
	api := &API{}
	handler := RejectForeignHosts(api.Handler())
	for _, tc := range []struct {
		path       string
		allowHTTPS bool
	}{
		{"/library/", true},
		{"/library/index.html", true},
		{"/admin/", true},
		{"/admin/index.html", true},
		{"/admin/terminal-wterm.html", false},
		{"/admin/terminal-standalone.html", false},
		{"/api/home", false},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://192.168.249.110:8090"+tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		policy := rec.Header().Get("Content-Security-Policy")
		hasHTTPS := strings.Contains(policy, "img-src 'self' data: https:;")
		if hasHTTPS != tc.allowHTTPS {
			t.Errorf("%s: external-image allowance=%v, want %v: %q", tc.path, hasHTTPS, tc.allowHTTPS, policy)
		}
		if strings.Contains(policy, "script-src https:") || strings.Contains(policy, "connect-src https:") {
			t.Errorf("%s: CDN images must not grant script or connection access: %q", tc.path, policy)
		}
	}
}
