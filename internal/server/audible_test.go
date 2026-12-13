package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/artwork"
)

func TestAudibleStatusReportsUnavailableWithoutHelper(t *testing.T) {
	a := &API{
		AudiblePythonPath: filepath.Join(t.TempDir(), "missing-python"),
		AudibleHelperPath: filepath.Join(t.TempDir(), "missing-helper"),
		AudibleStateDir:   t.TempDir(),
	}
	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/audible/status", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body == "" || !audibleContainsAll(body, `"available":false`, `"connected":false`, `"playback_ready":false`) {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAudibleStatusUsesOptionalHelper(t *testing.T) {
	dir := t.TempDir()
	python := filepath.Join(dir, "fake-python")
	helper := filepath.Join(dir, "helper.py")
	if err := os.WriteFile(helper, []byte("# helper marker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
printf '%s
' '{"available":true,"version":"test","connected":true,"marketplace":"DE","experimental":true,"playback_ready":false}'
`
	if err := os.WriteFile(python, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	a := &API{AudiblePythonPath: python, AudibleHelperPath: helper, AudibleStateDir: dir}
	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/audible/status", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !audibleContainsAll(body, `"available":true`, `"connected":true`, `"version":"test"`) {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAudibleCompleteAcceptsLegacyRelayStateField(t *testing.T) {
	a := &API{}
	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/audible/auth/complete", strings.NewReader(`{"callback_url":"https://www.amazon.de/ap/maplanding?code=test","relay_state":"legacy"}`))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)

	if rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("legacy relay_state must be accepted by the manual callback endpoint: %s", rec.Body.String())
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected no-pending-login conflict after successful JSON decoding, got status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func audibleContainsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(value, needle) {
			return false
		}
	}
	return true
}

func TestAudibleCoverEndpointCachesRemoteArtwork(t *testing.T) {
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xdb, 0x00, 0x43, 0x00})
	}))
	defer imageServer.Close()

	cache := artwork.New(t.TempDir())
	cache.Client = imageServer.Client()
	a := &API{ArtworkCache: cache, AllowInsecureArtworkURLs: true}
	a.audibleLibrary = []audibleSyncItem{{
		ASIN: "BOOK1", Title: "Book", Cover: imageServer.URL + "/cover.jpg",
	}}

	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/audible/cover/BOOK1", nil)
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if location := rec.Header().Get("Location"); !strings.HasPrefix(location, "/api/artwork/") {
		t.Fatalf("unexpected redirect location %q", location)
	}
	if path := cache.CachedPath("audible:probe:BOOK1"); path == "" {
		t.Fatal("Audible cover was not stored in the local artwork cache")
	}
}

func TestAudibleProviderProbeIsCachedUntilLoginChanges(t *testing.T) {
	dir := t.TempDir()
	python := filepath.Join(dir, "fake-python")
	helper := filepath.Join(dir, "helper.py")
	counter := filepath.Join(dir, "calls")
	if err := os.WriteFile(helper, []byte("# helper marker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho x >> '" + counter + "'\nprintf '%s\\n' '{\"connected\":true}'\n"
	if err := os.WriteFile(python, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a := &API{AudiblePythonPath: python, AudibleHelperPath: helper, AudibleStateDir: dir}
	calls := func() int {
		raw, _ := os.ReadFile(counter)
		return strings.Count(string(raw), "x")
	}
	for i := 0; i < 5; i++ {
		if connected, msg := a.audibleProbe(context.Background()); !connected || msg != "" {
			t.Fatalf("probe %d: connected=%v err=%q", i, connected, msg)
		}
	}
	if calls() != 1 {
		t.Fatalf("five provider-status polls must start the helper once, got %d", calls())
	}
	a.invalidateAudibleProbe()
	a.audibleProbe(context.Background())
	if calls() != 2 {
		t.Fatalf("a login change must force a fresh probe, got %d calls", calls())
	}
	a.audibleProbeAt = time.Now().Add(-audibleProbeTTL - time.Second)
	a.audibleProbe(context.Background())
	if calls() != 3 {
		t.Fatalf("an expired probe must be refreshed, got %d calls", calls())
	}
}
