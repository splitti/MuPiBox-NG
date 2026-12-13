package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestNASScanStatusEndpointAndQueuedState(t *testing.T) {
	api := &API{}
	if got := api.nasScanSnapshot(); got.State != "idle" {
		t.Fatalf("initial: %+v", got)
	}
	api.triggerNASReconcile(true)
	if got := api.nasScanSnapshot(); got.State != "queued" {
		t.Fatalf("queued: %+v", got)
	}
	mux := http.NewServeMux()
	api.registerNASRoutes(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/admin/nas/scan-status", nil)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body.String())
	}
	var got NASScanStatus
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "queued" {
		t.Fatalf("unexpected status %+v", got)
	}
}

func TestNASRescanPreservesLocalIndexWithoutRescanningLocalFiles(t *testing.T) {
	root := t.TempDir()
	mediaFile := filepath.Join(root, "song.mp3")
	if err := os.WriteFile(mediaFile, []byte("fake audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	indexed, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.Remove(mediaFile); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: s, Library: indexed}
	if err := api.rescanNASLibrary(); err != nil {
		t.Fatal(err)
	}
	got := api.nasScanSnapshot()
	if got.State != "complete" || got.SourcesComplete != 0 || got.SourcesTotal != 0 || got.FinishedAt == "" {
		t.Fatalf("status %+v", got)
	}
	if api.librarySnapshot() == indexed {
		t.Fatal("library snapshot must be replaced")
	}
	// The file disappeared after the original local scan. A NAS rescan must
	// keep the existing local index rather than (needlessly) walking it again.
	updated := api.librarySnapshot()
	if len(updated.Folders) != 1 || len(updated.Folders[0].Tracks) != 1 {
		t.Fatalf("local content discarded by NAS rescan: %+v", updated.Folders)
	}
}
