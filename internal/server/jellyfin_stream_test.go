package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Without the key of this start nobody gets a file, however local they look.
func TestJellyfinStreamNeedsKey(t *testing.T) {
	a := &API{}
	mux := http.NewServeMux()
	a.registerExternalMediaRoutes(mux)
	get := func(path, remote string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	own := strings.TrimPrefix(a.jellyfinStreamURL("item1"), "http://127.0.0.1:8090")
	if get("/api/external/jellyfin/stream/guess/item1", "127.0.0.1:1") != http.StatusForbidden ||
		get(own, "192.168.1.9:1") != http.StatusForbidden {
		t.Fatal("stream open to others")
	}
	// The right caller gets as far as the provider, which is not set up here.
	if code := get(own, "127.0.0.1:1"); code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
}
