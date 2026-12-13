package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stubFSUsage(t *testing.T, free uint64) {
	t.Helper()
	old := fsUsage
	fsUsage = func(string) (uint64, uint64, error) { return free, 1, nil }
	t.Cleanup(func() { fsUsage = old })
}

// Audit E3: a nearly full card is detected before anything is downloaded,
// written or stopped, with a message that says how much space is missing.
func TestInstallRefusesBeforeDownloadWhenStorageIsLow(t *testing.T) {
	services := &fakeServices{}
	engine, layout, root := newTestEngine(t, services, fakeHealth{}, &fakeSystemManager{})
	stubFSUsage(t, 100<<20)
	release := &Release{Version: "1.0.0", Artifact: "a.tar.gz", ArtifactURL: "file://" + filepath.Join(root, "missing.tar.gz"),
		SHA256: strings.Repeat("a", 64), Architecture: "arm64"}

	err := engine.Install(context.Background(), ChannelStable, release)
	if !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("Install err = %v, want ErrInsufficientStorage", err)
	}
	if !strings.Contains(err.Error(), "MB needed") || !strings.Contains(err.Error(), "100 MB free") {
		t.Fatalf("message lacks the numbers: %v", err)
	}
	if services.stopCalls != 0 {
		t.Fatal("services were stopped although the update could not fit")
	}
	if entries, _ := os.ReadDir(filepath.Join(layout.Root, "staging")); len(entries) != 0 {
		t.Fatalf("staging written: %v", entries)
	}
	status, _ := engine.Status.Read()
	if status.State != StateFailed || !strings.Contains(status.Error, "not enough free storage") {
		t.Fatalf("status = %+v", status)
	}
}

func TestCheckUpdateSpaceCountsReleaseAndBackupOnOneFilesystem(t *testing.T) {
	engine, _, _ := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})
	// No active release: minReleaseEstimate x 2.25 + database + reserve.
	need := uint64(minReleaseEstimate)*2 + minReleaseEstimate/4 + uint64(len("original-db")) + updateSpaceReserve
	stubFSUsage(t, need)
	if err := engine.checkUpdateSpace(); err != nil {
		t.Fatalf("exactly enough space refused: %v", err)
	}
	stubFSUsage(t, need-1)
	if err := engine.checkUpdateSpace(); !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("one byte short accepted: %v", err)
	}
}
