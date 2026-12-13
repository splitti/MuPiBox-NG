package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStandaloneTerminalIsOnlyShellDocument(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/admin/terminal-standalone.html", nil)
	response := httptest.NewRecorder()
	Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("standalone page status: %d", response.Code)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("standalone page must not be cached")
	}
	html := response.Body.String()
	for _, needle := range []string{"ng-terminal-screen", "terminal-standalone.js", "terminal-legacy.js", "ng-shell-overlay"} {
		if !strings.Contains(html, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	for _, resource := range []string{"terminal-legacy.js", "terminal-standalone.js", "terminal.css", "terminal-standalone.css", "vendor/xterm.js"} {
		if !strings.Contains(html, resource+"?v=") {
			t.Fatalf("unversioned terminal asset: %s", resource)
		}
	}
	if !strings.Contains(html, "mupibox-admin-version") {
		t.Fatal("standalone missing build fingerprint")
	}
	for _, needle := range []string{"id=\"admin-main\"", "id=\"admin-nav\"", "/admin/admin.js"} {
		if strings.Contains(html, needle) {
			t.Fatalf("Admin frame leaked to terminal page: %s", needle)
		}
	}
}

func TestStandaloneTerminalAssetsAreEmbedded(t *testing.T) {
	for _, name := range []string{"terminal-standalone.css", "terminal-standalone.js", "terminal-legacy.js", "terminal.css"} {
		w := httptest.NewRecorder()
		Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/"+name, nil))
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s must not be cached by the browser", name)
		}
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Errorf("%s not embedded: %d", name, w.Code)
		}
	}
}
