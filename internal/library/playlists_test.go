package library

import (
	"os"
	"path/filepath"
	"testing"
)

func writeLibraryFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for relative, content := range files {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func trackNames(tracks []Track) []string {
	names := make([]string, 0, len(tracks))
	for _, track := range tracks {
		names = append(names, filepath.Base(track.Path))
	}
	return names
}

func TestFolderPlaylistOrdersItsFolderInsteadOfBecomingAnEntry(t *testing.T) {
	root := t.TempDir()
	writeLibraryFiles(t, root, map[string]string{
		"Folge 001/01 Intro.mp3":   "audio",
		"Folge 001/02 Töröö.mp3":   "audio",
		"Folge 001/03 Ende.mp3":    "audio",
		"Folge 001/cover.jpg":      "jpg",
		"Folge 002/01 Anfang.mp3":  "audio",
		"Folge 002/02 Schluss.mp3": "audio",
	})
	// Mp3tag style: Windows-1252, CRLF, the other computer's absolute path
	// for one entry, and "01 Intro.mp3" missing from the list entirely.
	m3u := "#EXTM3U\r\n#EXTINF:12,Ende\r\n03 Ende.mp3\r\nC:\\Users\\kid\\Music\\Folge 001\\02 T\xf6r\xf6\xf6.mp3\r\n"
	if err := os.WriteFile(filepath.Join(root, "Folge 001", "mp3tag.m3u"), []byte(m3u), 0o644); err != nil {
		t.Fatal(err)
	}

	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 2 {
		t.Fatalf("folders=%d %#v", len(lib.Folders), lib.Folders)
	}
	for _, folder := range lib.Folders {
		if folder.Kind == "playlist" {
			t.Fatalf("folder playlist must not become its own entry: %#v", folder)
		}
	}
	got := trackNames(lib.Folders[0].Tracks)
	want := []string{"03 Ende.mp3", "02 Töröö.mp3", "01 Intro.mp3"}
	if lib.Folders[0].Relative != "Folge 001" || len(got) != len(want) {
		t.Fatalf("folder=%q tracks=%v", lib.Folders[0].Relative, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("playlist order not applied: got %v want %v", got, want)
		}
	}
	if other := trackNames(lib.Folders[1].Tracks); len(other) != 2 || other[0] != "01 Anfang.mp3" {
		t.Fatalf("folder without playlist changed: %v", other)
	}
}

func TestOnlyFirstFolderPlaylistDecidesTheOrder(t *testing.T) {
	root := t.TempDir()
	writeLibraryFiles(t, root, map[string]string{
		"Album/a.mp3": "audio",
		"Album/b.mp3": "audio",
		"Album/1.m3u": "b.mp3\na.mp3\n",
		"Album/2.m3u": "a.mp3\nb.mp3\n",
	})
	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("folders=%#v", lib.Folders)
	}
	if got := trackNames(lib.Folders[0].Tracks); got[0] != "b.mp3" || got[1] != "a.mp3" {
		t.Fatalf("first playlist must win: %v", got)
	}
}

func TestPlaylistAcrossFoldersStaysOwnEntryWithWindowsSeparators(t *testing.T) {
	root := t.TempDir()
	writeLibraryFiles(t, root, map[string]string{
		"Box/CD1/01.mp3": "audio",
		"Box/CD2/01.mp3": "audio",
		"Box/Box.m3u":    "CD2\\01.mp3\r\nCD1\\01.mp3\r\n",
	})
	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var playlist *Folder
	for i := range lib.Folders {
		if lib.Folders[i].Kind == "playlist" {
			playlist = &lib.Folders[i]
		}
	}
	if playlist == nil || len(playlist.Tracks) != 2 {
		t.Fatalf("cross-folder playlist missing: %#v", lib.Folders)
	}
	if filepath.Base(filepath.Dir(playlist.Tracks[0].Path)) != "CD2" || filepath.Base(filepath.Dir(playlist.Tracks[1].Path)) != "CD1" {
		t.Fatalf("backslash entries not resolved in order: %v", playlist.Tracks)
	}
}

func TestDecodePlaylistTextFallsBackToWindows1252(t *testing.T) {
	if got := decodePlaylistText([]byte("T\xf6r\xf6\xf6 \x80 \x96")); got != "Töröö € –" {
		t.Fatalf("got %q", got)
	}
	if got := decodePlaylistText([]byte("Töröö")); got != "Töröö" {
		t.Fatalf("valid UTF-8 changed: %q", got)
	}
}
