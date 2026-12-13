package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWTermStandaloneServesVersionedLocalAssets(t *testing.T) {
	h := Handler()
	req := httptest.NewRequest(http.MethodGet, "/admin/terminal-wterm.html", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("wterm document HTTP %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("wterm document must not be cached")
	}
	html := w.Body.String()
	for _, needle := range []string{
		"mupibox-admin-version",
		"/admin/terminal-wterm.js?v=",
		"/admin/terminal-wterm.css?v=",
		"/admin/vendor/wterm/wterm.css?v=",
		"id=\"wterm-terminal\"",
		"id=\"wterm-paste-input\"",
		"/admin/terminal-standalone.html",
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("missing wterm document part %q", needle)
		}
	}
	for _, bad := range []string{"/admin/admin.js", "/admin/vendor/xterm.js", "https://cdn", "/admin/vendor/xterm.css"} {
		if strings.Contains(html, bad) {
			t.Errorf("wterm page unexpectedly includes %q", bad)
		}
	}
}

func TestWTermAssetsEmbeddedWithoutSeparateServer(t *testing.T) {
	h := Handler()
	for _, file := range []string{
		"terminal-wterm.js", "terminal-wterm.css",
		"vendor/wterm/wterm.js", "vendor/wterm/wterm.css",
		"vendor/wterm/ghostty-vt.wasm",
	} {
		t.Run(file, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/"+file, nil))
			if w.Code != http.StatusOK || w.Body.Len() == 0 {
				t.Fatalf("static asset %s HTTP %d (%d bytes)", file, w.Code, w.Body.Len())
			}
			if strings.Contains(file, "terminal-wterm.") {
				if w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s must not remain stale", file)
				}
			}
		})
	}
}

func TestWTermIsLoadedOnlyOnDemand(t *testing.T) {
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/", nil))
	if w.Code != 200 {
		t.Fatalf("Admin status %d", w.Code)
	}
	html := w.Body.String()
	if !strings.Contains(html, "href=\"/admin/terminal-wterm.html\"") {
		t.Fatalf("Admin pop-out link does not open wterm")
	}
	for _, script := range []string{"<script src=\"/admin/terminal-wterm.js", "<script type=\"module\" src=\"/admin/terminal-wterm.js"} {
		if strings.Contains(html, script) {
			t.Fatalf("wterm must not be loaded by the regular Admin page")
		}
	}
}
