package server

import (
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestNASIndexSnapshotsOfRemovedSourcesAreDeleted(t *testing.T) {
	dir := t.TempDir()
	api := &API{NASIndexDir: dir}
	kept, _ := store.NASSourceRef("nas-a", "Hörbücher")
	removed, _ := store.NASSourceRef("nas-a", "Fotos")
	for _, ref := range []string{kept, removed} {
		path := api.nasIndexSnapshotPath(ref)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".sum", []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, "library-metadata-abc.json")
	if err := os.WriteFile(other, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	api.removeStaleNASIndexSnapshots([]store.NASMount{{ID: "nas-a", MediaPaths: []string{"Hörbücher"}}})
	if _, err := os.Stat(api.nasIndexSnapshotPath(kept)); err != nil {
		t.Fatalf("configured source lost its snapshot: %v", err)
	}
	for _, path := range []string{api.nasIndexSnapshotPath(removed), api.nasIndexSnapshotPath(removed) + ".sum"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale %s kept: %v", filepath.Base(path), err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated file removed: %v", err)
	}
	if (&API{}).nasIndexSnapshotPath(kept) != "" {
		t.Fatal("snapshots must be disabled without NASIndexDir")
	}
}

func TestPublishedSourceFoldersSelectsOnlyThatSource(t *testing.T) {
	api := &API{Library: &library.Library{Folders: []library.Folder{
		{ID: "l", Source: ""}, {ID: "a1", Source: "nas:a"}, {ID: "b1", Source: "nas:b"}, {ID: "a2", Source: "nas:a"},
	}}}
	got := api.publishedSourceFolders("nas:a")
	if len(got) != 2 || got["a1"].ID != "a1" || got["a2"].ID != "a2" {
		t.Fatalf("got %+v", got)
	}
}

func TestNASMountsPendingOnlyForEnabledUnmountedShares(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := &API{Store: s}
	if api.nasMountsPending() {
		t.Fatal("no shares configured, nothing pending")
	}
	if err := s.SaveNASMounts([]store.NASMount{{ID: "nas-off", Name: "Aus", Server: "nas", Share: "x", AuthMode: "guest", Enabled: false}}); err != nil {
		t.Fatal(err)
	}
	if api.nasMountsPending() {
		t.Fatal("a disabled share must not keep the fast boot retry running")
	}
	if err := s.SaveNASMounts([]store.NASMount{{ID: "nas-on", Name: "An", Server: "nas", Share: "x", AuthMode: "guest", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if !api.nasMountsPending() {
		t.Fatal("an enabled share that is not mounted is pending")
	}
}
