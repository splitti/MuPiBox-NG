package library

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func snapshotTestLibrary(t *testing.T) (string, *Library) {
	t.Helper()
	root := t.TempDir()
	for d := 0; d < 3; d++ {
		dir := filepath.Join(root, fmt.Sprintf("Buch %d", d))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 4; i++ {
			writeTaggedMP3(t, filepath.Join(dir, fmt.Sprintf("%02d.mp3", i)),
				id3TextFrame("TIT2", fmt.Sprintf("Kapitel %d", i)), id3TextFrame("TALB", fmt.Sprintf("Buch %d", d)), id3TextFrame("TPE1", "Autorin"))
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Buch 0", "cover.jpg"), testJPEG, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTaggedMP3(t, filepath.Join(root, "Buch 1", "00.mp3"), id3TextFrame("TIT2", "Kapitel 0"), id3APICWithImage(testJPEG))
	lib, err := ScanExternal(SourceRoot{ID: "nas:snap", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	return canonicalRoot(t, root), lib
}

func TestFolderSnapshotRoundTripRestoresThePublishedIndex(t *testing.T) {
	root, lib := snapshotTestLibrary(t)
	path := filepath.Join(t.TempDir(), "nas-index.gob")
	written, err := SaveFolderSnapshot(path, "nas:snap", root, lib.Folders)
	if err != nil || !written {
		t.Fatalf("save: written=%v err=%v", written, err)
	}
	loaded, err := LoadFolderSnapshot(path, "nas:snap", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != len(lib.Folders) {
		t.Fatalf("loaded %d folders, want %d", len(loaded), len(lib.Folders))
	}
	for i, want := range lib.Folders {
		got := loaded[i]
		if got.ID != want.ID || got.Name != want.Name || got.Relative != want.Relative || got.Source != want.Source ||
			got.Cover != want.Cover || got.CoverPath != want.CoverPath || got.EmbeddedCoverPath != want.EmbeddedCoverPath {
			t.Fatalf("folder %d: got %+v want %+v", i, got, want)
		}
		if !sameTracks(got.Tracks, want.Tracks) {
			t.Fatalf("folder %s: tracks differ\n got %+v\nwant %+v", want.Relative, got.Tracks, want.Tracks)
		}
	}
	// Repeated tag values are shared after loading.
	a, b := loaded[2].Tracks[0].Metadata.Artist, loaded[2].Tracks[1].Metadata.Artist
	if a != "Autorin" || b != a || unsafe.StringData(a) != unsafe.StringData(b) {
		t.Fatalf("artist values %q %q are not shared", a, b)
	}
}

func TestFolderSnapshotIsOnlyRewrittenWhenTheIndexChanged(t *testing.T) {
	root, lib := snapshotTestLibrary(t)
	path := filepath.Join(t.TempDir(), "nas-index.gob")
	if written, err := SaveFolderSnapshot(path, "nas:snap", root, lib.Folders); err != nil || !written {
		t.Fatalf("first save: %v %v", written, err)
	}
	if written, err := SaveFolderSnapshot(path, "nas:snap", root, lib.Folders); err != nil || written {
		t.Fatalf("unchanged index rewritten: %v %v", written, err)
	}
	lib.Folders[0].Tracks[0].Title = "Neu"
	if written, err := SaveFolderSnapshot(path, "nas:snap", root, lib.Folders); err != nil || !written {
		t.Fatalf("changed index not written: %v %v", written, err)
	}
}

func TestFolderSnapshotOfAnotherSourceOrRootIsRejected(t *testing.T) {
	root, lib := snapshotTestLibrary(t)
	path := filepath.Join(t.TempDir(), "nas-index.gob")
	if _, err := SaveFolderSnapshot(path, "nas:snap", root, lib.Folders); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFolderSnapshot(path, "nas:other", root); err != ErrSnapshotMismatch {
		t.Fatalf("other source: %v", err)
	}
	if _, err := LoadFolderSnapshot(path, "nas:snap", root+"-moved"); err != ErrSnapshotMismatch {
		t.Fatalf("other root: %v", err)
	}
	if err := os.WriteFile(path, []byte("kaputt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFolderSnapshot(path, "nas:snap", root); err == nil {
		t.Fatal("corrupt snapshot accepted")
	}
}

// A rescan keeps sharing the published track slices of unchanged folders,
// so publishing the result does not hold every NAS track twice.
func TestRescanSharesTracksOfUnchangedFolders(t *testing.T) {
	root, first := snapshotTestLibrary(t)
	previous := map[string]Folder{}
	for _, folder := range first.Folders {
		previous[folder.ID] = folder
	}
	writeTaggedMP3(t, filepath.Join(root, "Buch 2", "99.mp3"), id3TextFrame("TIT2", "Neu"))
	second, err := ScanExternalWithOptions(SourceRoot{ID: "nas:snap", Root: root, Provider: "nas"}, ScanOptions{Previous: previous})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range second.Folders {
		before := previous[folder.ID]
		shared := len(folder.Tracks) > 0 && len(before.Tracks) > 0 && &folder.Tracks[0] == &before.Tracks[0]
		if folder.Relative == "Buch 2" {
			if shared || len(folder.Tracks) != 5 {
				t.Fatalf("changed folder must get its new tracks: shared=%v n=%d", shared, len(folder.Tracks))
			}
		} else if !shared {
			t.Fatalf("unchanged folder %s was copied instead of shared", folder.Relative)
		}
	}
}
