package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A download that breaks off mid-transfer used to leave the partial archive
// in the staging directory, where nothing ever removed it.
func TestEngineInstallRemovesPartialArchiveAfterFailedDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		_, _ = w.Write([]byte("partial artifact bytes"))
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close() // connection lost mid-transfer
		}
	}))
	defer server.Close()
	engine, layout, _ := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})
	release := &Release{Version: "0.2.0-alpha.1", ArtifactURL: server.URL + "/artifact.tar.gz", SHA256: "00", Architecture: "arm64"}
	if err := engine.Install(context.Background(), ChannelAlpha, release); err == nil {
		t.Fatal("expected the interrupted download to fail the install")
	}
	archive := filepath.Join(layout.Root, "staging", release.Version+".tar.gz")
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("partial archive left behind at %s (stat err %v)", archive, err)
	}
}
