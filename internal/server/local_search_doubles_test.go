package server

import (
	"path/filepath"
	"testing"

	"mupibox/internal/library"
)

// Issue 158: one folder with album tags is one hit, however the names are
// spelled; an album that is only part of a folder or spans two stays.
func TestTagAlbumThatIsAFolderIsListedOnce(t *testing.T) {
	root := t.TempDir()
	track := func(dir, name string) library.Track {
		return library.Track{Title: name, Path: filepath.Join(root, dir, name+".mp3")}
	}
	one := []library.Track{track("f2", "a"), track("f2", "b")}
	two := []library.Track{track("f3", "a"), track("f3", "b")}
	lib := &library.Library{Root: root, Folders: []library.Folder{
		{ID: "l2", Name: "Folge 02 - Zoo", Relative: "f2", Tracks: one},
		{ID: "l3", Name: "Folge 03 - Zoo", Relative: "f3", Tracks: two},
	}, Metadata: library.MetadataIndex{
		Albums: []library.MetadataAlbum{
			{ID: "a2", Name: "Folge 02: Zoo", Artist: "Benni", FolderID: "v2"},
			{ID: "a3", Name: "Halbes Zoo", FolderID: "v3"},
			{ID: "a4", Name: "Gemischtes Zoo", FolderID: "v4"},
		},
		Playable: map[string]library.Folder{
			"v2": {ID: "v2", Kind: "album", Tracks: []library.Track{one[1], one[0]}},
			"v3": {ID: "v3", Kind: "album", Tracks: two[:1]},
			"v4": {ID: "v4", Kind: "album", Tracks: []library.Track{one[0], two[0]}},
		},
	}}
	names := func(query string) []string {
		var out []string
		for _, item := range localLibrarySearch(lib, query, 50) {
			out = append(out, item.DisplayName)
		}
		return out
	}
	got := names("Zoo")
	want := []string{"Folge 02 - Zoo", "Halbes Zoo", "Gemischtes Zoo", "Folge 03 - Zoo"}
	if len(got) != len(want) {
		t.Fatalf("hits %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("hits %q, want %q", got, want)
		}
	}
	// Found by the artist of the tags only: the album name, the folder plays.
	hits := localLibrarySearch(lib, "Benni", 50)
	if len(hits) != 1 || hits[0].DisplayName != "Folge 02: Zoo" || hits[0].PlaybackTarget.ID != "l2" {
		t.Fatalf("hits %+v", hits)
	}
}
