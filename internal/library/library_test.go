package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanAndContainment(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private.mp3")
	os.WriteFile(outside, []byte("secret"), 0600)
	dir := filepath.Join(root, "Story")
	os.Mkdir(dir, 0700)
	for _, n := range []string{"10.mp3", "2.mp3", "01.mp3", "cover.jpg", "notes.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte("fixture"), 0600)
	}
	os.Symlink(outside, filepath.Join(dir, "escape.mp3"))
	os.Mkdir(filepath.Join(root, ".private"), 0700)
	os.WriteFile(filepath.Join(root, ".private", "hidden.mp3"), nil, 0600)
	l, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Folders) != 1 {
		t.Fatalf("folders: %+v", l.Folders)
	}
	f := l.Folders[0]
	if len(f.Tracks) != 3 || f.Tracks[0].Title != "01" || f.Tracks[1].Title != "2" || f.Tracks[2].Title != "10" {
		t.Fatalf("order: %+v", f.Tracks)
	}
	if f.Cover == "" {
		t.Fatal("cover missing")
	}
	os.Remove(f.Tracks[0].Path)
	os.Symlink(outside, f.Tracks[0].Path)
	if l.Validate(f.Tracks[0].Path) == nil {
		t.Fatal("accepted escaped symlink after scan")
	}
	again, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if again.Folders[0].ID != f.ID {
		t.Fatal("folder identity changed")
	}
}
func TestScanUsesAnyImageInMediaFolderAsCoverFallback(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Das Dorf", "Staffel 1 - Folge 1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Teil 1.mp3"), []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "S1F1.jpg")
	if err := os.WriteFile(image, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("folders=%#v", lib.Folders)
	}
	if lib.Folders[0].CoverPath != image || lib.Folders[0].Cover == DefaultCover {
		t.Fatalf("fallback cover not used: %#v", lib.Folders[0])
	}
}

func TestEmptyAndMissing(t *testing.T) {
	l, e := Scan(t.TempDir())
	if e != nil || l.Folders == nil || len(l.Folders) != 0 {
		t.Fatalf("%+v %v", l, e)
	}
	if _, e = Scan(filepath.Join(t.TempDir(), "missing")); e == nil {
		t.Fatal("expected missing directory error")
	}
}

func TestDirectories(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Stories", "Series"), 0700)
	os.Mkdir(filepath.Join(root, ".hidden"), 0700)
	directories, err := Directories(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(directories) != 2 || directories[0].Path != "Stories" || directories[1].Path != "Stories/Series" {
		t.Fatalf("unexpected directories: %#v", directories)
	}
}

func TestScanWithSourcesNamespacesNASAndAllowsPlaybackPaths(t *testing.T) {
	local := t.TempDir()
	localAlbum := filepath.Join(local, "Local Album")
	if err := os.Mkdir(localAlbum, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localAlbum, "01.mp3"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	nas := t.TempDir()
	nasAlbum := filepath.Join(nas, "Album 1")
	if err := os.Mkdir(nasAlbum, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nasAlbum, "01.mp3"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := ScanWithSources(local, []SourceRoot{{ID: "nas:home:phil", Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 2 {
		t.Fatalf("folders=%#v", lib.Folders)
	}
	var nasFolder Folder
	for _, f := range lib.Folders {
		if f.Source == "nas:home:phil" {
			nasFolder = f
		}
	}
	if nasFolder.ID == "" || len(nasFolder.Tracks) != 1 || nasFolder.Tracks[0].Provider != "nas" {
		t.Fatalf("nas folder=%#v", nasFolder)
	}
	if err := lib.Validate(nasFolder.Tracks[0].Path); err != nil {
		t.Fatalf("NAS track rejected: %v", err)
	}
	localOnly, err := Scan(local)
	if err != nil {
		t.Fatal(err)
	}
	if localOnly.Folders[0].ID == nasFolder.ID {
		t.Fatal("NAS namespace collided with local folder id")
	}
	if err := localOnly.Validate(nasFolder.Tracks[0].Path); err == nil {
		t.Fatal("local-only library accepted NAS path")
	}
}

func TestNASExcludeSkipsPhotoTree(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"Musik/01.mp3", "00_Bilder/photo.jpg", "00_Bilder/deep/song.mp3"} {
		abs := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := ScanExternal(SourceRoot{
		ID: "nas:test", Root: root, Provider: "nas", ExcludeDirs: []string{"00_Bilder"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 || len(lib.Folders[0].Tracks) != 1 {
		t.Fatalf("photo subtree not excluded: %#v", lib.Folders)
	}
}

func TestIndexedTrackRevisionStableAndChangesAfterReplacement(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Books")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "02.wav")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func() Track {
		lib, err := Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		return lib.Folders[0].Tracks[len(lib.Folders[0].Tracks)-1]
	}
	original := read()
	again := read()
	if original.ID != again.ID || original.IndexedRevision == "" || original.IndexedRevision != again.IndexedRevision {
		t.Fatal("reference changed without file modification")
	}
	if err := os.WriteFile(filepath.Join(dir, "01.wav"), []byte("inserted"), 0600); err != nil {
		t.Fatal(err)
	}
	moved := read()
	if moved.ID != original.ID || moved.IndexedRevision != original.IndexedRevision {
		t.Fatal("unrelated insertion changed title identity")
	}
	if err := os.WriteFile(path, []byte("different size replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	replacement := read()
	if replacement.ID != original.ID || replacement.IndexedRevision == original.IndexedRevision {
		t.Fatal("replacement at same path not detected")
	}
}

func TestValidateRejectsNoncanonicalAndOutsidePaths(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "track.mp3")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	l := &Library{Roots: []string{root}}
	if err := l.Validate(path); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"track.mp3", root, root + "/./track.mp3", root + "/../" + filepath.Base(root) + "/track.mp3", filepath.Join(t.TempDir(), "outside.mp3")} {
		if l.Validate(name) == nil {
			t.Errorf("accepted unsafe path: %q", name)
		}
	}
}
