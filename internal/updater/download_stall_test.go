package updater

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func withDownloadStallTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	previous := downloadStallTimeout
	downloadStallTimeout = d
	t.Cleanup(func() { downloadStallTimeout = previous })
}

// stallingServer sends headers and a first chunk, then stops sending
// without closing the connection.
func stallingServer(t *testing.T, sendHeaders bool) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sendHeaders {
			w.Header().Set("Content-Length", "1048576")
			_, _ = w.Write([]byte("first chunk"))
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) }) // runs first: lets Close return
	return server
}

func downloadWithin(t *testing.T, url string, limit time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	dst := filepath.Join(t.TempDir(), "artifact.tar.gz")
	go func() { done <- Download(context.Background(), url, dst) }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("download did not give up on a stalled connection within %s", limit)
		return nil
	}
}

func TestDownloadAbortsStalledBody(t *testing.T) {
	withDownloadStallTimeout(t, 200*time.Millisecond)
	err := downloadWithin(t, stallingServer(t, true).URL, 5*time.Second)
	if !errors.Is(err, errDownloadStalled) {
		t.Fatalf("expected a stall error, got %v", err)
	}
}

func TestDownloadAbortsServerWithoutHeaders(t *testing.T) {
	withDownloadStallTimeout(t, 200*time.Millisecond)
	err := downloadWithin(t, stallingServer(t, false).URL, 5*time.Second)
	if !errors.Is(err, errDownloadStalled) {
		t.Fatalf("expected a stall error, got %v", err)
	}
}

// A slow but steadily progressing download must never be cut off, even if
// it takes far longer than the stall timeout overall.
func TestDownloadKeepsSlowButProgressingTransfer(t *testing.T) {
	withDownloadStallTimeout(t, 300*time.Millisecond)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 10; i++ {
			_, _ = w.Write([]byte("chunk"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer server.Close()
	if err := downloadWithin(t, server.URL, 5*time.Second); err != nil {
		t.Fatalf("slow but progressing download failed: %v", err)
	}
}

// The caller's own cancellation keeps its original error.
func TestDownloadCallerCancellationIsNotReportedAsStall(t *testing.T) {
	withDownloadStallTimeout(t, time.Minute)
	server := stallingServer(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := Download(ctx, server.URL, filepath.Join(t.TempDir(), "artifact.tar.gz"))
	if err == nil || errors.Is(err, errDownloadStalled) {
		t.Fatalf("expected the caller's deadline error, got %v", err)
	}
}
