package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLibraryBrowserAvailablePubliclyAndInAdmin(t *testing.T) {
	handler := Handler()
	get := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	admin := get("/admin/")
	for _, marker := range []string{"/library/browser.js?v=", "/library/browser.css?v=", `id="admin-library-browser"`, `data-admin-view="library-browser"`} {
		if !strings.Contains(admin, marker) {
			t.Errorf("admin missing %q", marker)
		}
	}
	public := get("/library/")
	if !strings.Contains(public, `class="mupi-library-brand"`) ||
		!strings.Contains(public, `src="/admin/assets/mupi-loading-wordmark.png"`) ||
		strings.Contains(public, `class="mupi-library-public-label"`) {
		t.Fatal("public header must show the official MuPiBox wordmark image without a duplicate text label")
	}
	wordmark := get("/admin/assets/mupi-loading-wordmark.png")
	if !strings.HasPrefix(wordmark, "\x89PNG") {
		t.Fatal("wordmark image must be available to the public library")
	}
	for _, marker := range []string{`id="public-library-browser"`, `/library/browser.js`, `/library/browser.css`, `/library/player.js`, `id="mupi-web-player"`, `id="mupi-player-toggle"`, `id="mupi-player-volume"`, `id="mupi-player-progress"`} {
		if !strings.Contains(public, marker) {
			t.Errorf("public missing %q", marker)
		}
	}
	if strings.Contains(public, "library-delete") || strings.Contains(public, "/api/admin/library/folders/") {
		t.Fatal("public library page must not expose deletion")
	}
	script := get("/library/browser.js")
	if !strings.Contains(script, "if(this.admin&&provider==='local-library'&&") ||
		!strings.Contains(script, "this.manager=this.admin?this.createManagerDialog():null;") ||
		!strings.Contains(script, "mupi-library-more-options") {
		t.Fatal("local media management controls are not Admin-gated")
	}
	for _, path := range []string{"/", "/index.html"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "192.168.249.110"
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/library/" {
			t.Fatalf("%s should redirect to public library: %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, host := range []string{"192.168.249.110:8090", "app.mupibox.de", "music.example.org"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="admin-nav"`) {
			t.Errorf("admin root should survive for remote and :8090 hosts: %s returned %d", host, rec.Code)
		}
	}
	for _, marker := range []string{"mupi-library-new-badge", "/api/library/recent", "item.release_date||item.published_at", "10*86400000", "recentBusy"} {
		if !strings.Contains(script, marker) {
			t.Errorf("new release badge behavior missing: %s", marker)
		}
	}
	if !strings.Contains(get("/library/browser.css"), ".mupi-library-new-badge") {
		t.Error("new release badge style missing")
	}
	if !strings.Contains(script, "drawSources") || !strings.Contains(script, "mupi-library-shelf") {
		t.Fatal("public library should offer source filters and Box-style cover shelves")
	}
}

func TestLibraryFavoritesAccessibleInWebAndTouchAssets(t *testing.T) {
	handler := Handler()
	fetch := func(path string) string {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, recorder.Code)
		}
		return recorder.Body.String()
	}
	js := fetch("/library/browser.js")
	for _, marker := range []string{"'/api/favorites'", "'/api/favorites/toggle'", "mupi-library-favorite", "favoriteSnapshot", "Zu Favoriten hinzufügen", "Aus Favoriten entfernen"} {
		if !strings.Contains(js, marker) {
			t.Errorf("missing favorite browser integration %q", marker)
		}
	}
	if !strings.Contains(fetch("/library/browser.css"), ".mupi-library-favorite") {
		t.Fatal("favorites heart css missing")
	}
}
