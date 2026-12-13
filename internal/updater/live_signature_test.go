//go:build live

package updater

import (
	"context"
	"testing"
	"time"
)

// TestLivePublishedManifestSignature verifies the signatures of what is
// actually published on releases.mupibox.de with the key embedded in this
// build: the manifest and the release history must verify, and every
// channel release must name an artifact with a SHA256. Run before and after
// publishing: go test -tags live -run TestLivePublished ./internal/updater/
func TestLivePublishedManifestSignature(t *testing.T) {
	const source = "https://releases.mupibox.de/manifest.json"
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	manifest, err := DefaultManifestFetcher(ctx, source)
	if err != nil {
		t.Fatalf("published manifest does not verify: %v", err)
	}
	if len(manifest.Channels) == 0 {
		t.Fatal("published manifest has no channels")
	}
	for name, release := range manifest.Channels {
		if release == nil {
			continue
		}
		t.Logf("channel %s: %s (%s, sha256 %s…)", name, release.Version, release.Architecture, release.SHA256[:12])
		if release.Version == "" || release.Artifact == "" || len(release.SHA256) != 64 || release.Architecture != "arm64" {
			t.Fatalf("channel %s lists no installable arm64 artifact: %+v", name, release)
		}
	}
	history, err := LoadReleaseHistory(ctx, source)
	if err != nil {
		t.Fatalf("published release history does not verify: %v", err)
	}
	if len(history.Releases) == 0 {
		t.Fatal("published release history is empty")
	}
	t.Logf("history: %d releases, newest %s", len(history.Releases), history.Releases[0].Version)
}
