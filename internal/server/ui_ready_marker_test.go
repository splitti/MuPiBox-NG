package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func postUIReady(api *API, remote string) int {
	req := httptest.NewRequest(http.MethodPost, "/api/ui/ready", nil)
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	return rec.Code
}

// Boot services ordered after the UI wait for this file instead of polling
// the journal ten times a second.
func TestUIReadyCreatesRuntimeMarker(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ui-ready")
	api := &API{UIReadyMarker: marker}
	if code := postUIReady(api, "127.0.0.1:40000"); code != http.StatusNoContent {
		t.Fatalf("ready: status %d", code)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("marker missing: %v", err)
	}
	select {
	case <-api.UIReadySignal():
	default:
		t.Fatal("UI ready signal not closed")
	}
	if code := postUIReady(api, "127.0.0.1:40000"); code != http.StatusNoContent {
		t.Fatalf("repeated ready: status %d", code)
	}
}

func TestUIReadyFromRemoteAddressCreatesNoMarker(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ui-ready")
	api := &API{UIReadyMarker: marker}
	if code := postUIReady(api, "192.0.2.10:40000"); code != http.StatusForbidden {
		t.Fatalf("remote ready: status %d", code)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a remote client must not create the marker: %v", err)
	}
}

// Without the runtime directory (older unit file, development host) the UI
// still becomes ready; the boot services fall back to the journal.
func TestUIReadyWithoutRuntimeDirectoryStillSignals(t *testing.T) {
	api := &API{UIReadyMarker: filepath.Join(t.TempDir(), "missing", "ui-ready")}
	if code := postUIReady(api, "127.0.0.1:40000"); code != http.StatusNoContent {
		t.Fatalf("ready: status %d", code)
	}
	select {
	case <-api.UIReadySignal():
	default:
		t.Fatal("UI ready signal not closed")
	}
}
