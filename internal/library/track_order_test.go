package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func useTrackOrder(t *testing.T, order TrackOrder) {
	t.Helper()
	before := activeTrackOrder.Load()
	t.Cleanup(func() { activeTrackOrder.Store(before) })
	SetTrackOrder(order)
}

func tagged(title, track, disc string) string {
	frames := [][]byte{}
	for _, f := range [][2]string{{"TIT2", title}, {"TRCK", track}, {"TPOS", disc}} {
		if f[1] != "" {
			frames = append(frames, id3TextFrame(f[0], f[1]))
		}
	}
	return string(taggedMP3Bytes(frames...))
}

func scanOne(t *testing.T, files map[string]string) (*Library, string) {
	t.Helper()
	root := t.TempDir()
	writeLibraryFiles(t, root, files)
	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return lib, root
}

func wantOrder(t *testing.T, tracks []Track, want ...string) {
	t.Helper()
	if got := trackNames(tracks); !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}
}

func TestTrackOrderByTags(t *testing.T) {
	useTrackOrder(t, OrderByTags)
	for name, tc := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"numbered files without track number": {map[string]string{
			"01 - Start.mp3": tagged("Start", "", ""), "02 - Abenteuer.mp3": tagged("Abenteuer", "", ""), "10 - Ende.mp3": tagged("Ende", "", "")},
			[]string{"01 - Start.mp3", "02 - Abenteuer.mp3", "10 - Ende.mp3"}},
		"track number beats the file name": {map[string]string{
			"a.mp3": tagged("A", "2/2", ""), "b.mp3": tagged("B", "1/2", "")}, []string{"b.mp3", "a.mp3"}},
		"equal track numbers": {map[string]string{
			"2.mp3": tagged("A", "1", ""), "1.mp3": tagged("B", "1", "")}, []string{"1.mp3", "2.mp3"}},
		"some without number follow": {map[string]string{
			"0.mp3": tagged("A", "", ""), "x.mp3": tagged("B", "7", "")}, []string{"x.mp3", "0.mp3"}},
		"discs": {map[string]string{
			"a.mp3": tagged("A", "1", "2"), "b.mp3": tagged("B", "2", "1"), "c.mp3": tagged("C", "1", "1")}, []string{"c.mp3", "b.mp3", "a.mp3"}},
		"extension is not part of the name": {map[string]string{
			"Folge 1 Teil 2.mp3": "x", "Folge 1.mp3": "x"}, []string{"Folge 1.mp3", "Folge 1 Teil 2.mp3"}},
		"playlist first, the rest behind": {map[string]string{
			"a.mp3": tagged("A", "1", ""), "b.mp3": tagged("B", "2", ""), "c.mp3": tagged("C", "3", ""), "l.m3u": "c.mp3\nb.mp3\n"},
			[]string{"c.mp3", "b.mp3", "a.mp3"}},
	} {
		t.Run(name, func(t *testing.T) {
			lib, _ := scanOne(t, prefixed("Album/", tc.files))
			if len(lib.Folders) != 1 {
				t.Fatalf("folders %d", len(lib.Folders))
			}
			wantOrder(t, lib.Folders[0].Tracks, tc.want...)
		})
	}
}

func prefixed(dir string, files map[string]string) map[string]string {
	out := map[string]string{}
	for name, content := range files {
		out[dir+name] = content
	}
	return out
}

func TestTrackOrderByFileNameIgnoresTagsAndFolderPlaylist(t *testing.T) {
	useTrackOrder(t, OrderByFileName)
	lib, _ := scanOne(t, map[string]string{
		"Album/2.mp3": tagged("A", "1", "1"), "Album/10.mp3": tagged("B", "2", "1"), "Album/1.mp3": tagged("C", "9", "2"),
		"Album/playlist.m3u": "10.mp3\n2.mp3\n1.mp3\n",
		"Mix/mix.m3u":        "../Album/10.mp3\n../Album/1.mp3\n",
	})
	// The folder's own playlist must not turn into a second album.
	if len(lib.Folders) != 2 {
		t.Fatalf("folders %d", len(lib.Folders))
	}
	for _, f := range lib.Folders {
		if f.Kind == "playlist" {
			wantOrder(t, f.Tracks, "10.mp3", "1.mp3")
		} else {
			wantOrder(t, f.Tracks, "1.mp3", "2.mp3", "10.mp3")
		}
	}
}

func TestSwitchingTheOrderNeedsNoScanAndKeepsReadersSafe(t *testing.T) {
	useTrackOrder(t, OrderByTags)
	lib, root := scanOne(t, map[string]string{
		"Album/1.mp3": tagged("A", "3", ""), "Album/2.mp3": tagged("B", "2", ""), "Album/3.mp3": tagged("C", "1", ""),
		"Liste/1.mp3": "x", "Liste/2.mp3": "x", "Liste/l.m3u": "2.mp3\n1.mp3\n",
	})
	if err := os.RemoveAll(filepath.Join(root, "Album")); err != nil {
		t.Fatal(err)
	}
	reader := lib.Folders[0].Tracks
	if SetTrackOrder(OrderByTags) {
		t.Fatal("unchanged setting reported as change")
	}
	if !SetTrackOrder(OrderByFileName) {
		t.Fatal("change not reported")
	}
	ApplyTrackOrder(lib.Folders)
	wantOrder(t, lib.Folders[0].Tracks, "1.mp3", "2.mp3", "3.mp3")
	wantOrder(t, lib.Folders[1].Tracks, "1.mp3", "2.mp3")
	wantOrder(t, reader, "3.mp3", "2.mp3", "1.mp3")
	SetTrackOrder(OrderByTags)
	ApplyTrackOrder(lib.Folders)
	wantOrder(t, lib.Folders[0].Tracks, "3.mp3", "2.mp3", "1.mp3")
	wantOrder(t, lib.Folders[1].Tracks, "2.mp3", "1.mp3")
}

func TestSnapshotKeepsPlaylistPlacesAndOldSnapshotsTheirOrder(t *testing.T) {
	useTrackOrder(t, OrderByTags)
	root := t.TempDir()
	writeLibraryFiles(t, root, map[string]string{"A/1.mp3": "x", "A/2.mp3": "x", "A/l.m3u": "2.mp3\n1.mp3\n"})
	lib, err := ScanExternal(SourceRoot{ID: "nas", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "index.gob")
	if _, err := SaveFolderSnapshot(path, "nas", lib.Roots[0], lib.Folders); err != nil {
		t.Fatal(err)
	}
	SetTrackOrder(OrderByFileName)
	ApplyTrackOrder(lib.Folders)
	if written, err := SaveFolderSnapshot(path, "nas", lib.Roots[0], lib.Folders); err != nil || !written {
		t.Fatalf("new order not saved: %v %v", written, err)
	}
	SetTrackOrder(OrderByTags)
	loaded, err := LoadFolderSnapshot(path, "nas", lib.Roots[0])
	if err != nil {
		t.Fatal(err)
	}
	wantOrder(t, loaded[0].Tracks, "1.mp3", "2.mp3")
	ApplyTrackOrder(loaded)
	wantOrder(t, loaded[0].Tracks, "2.mp3", "1.mp3")

	// Written before the places were stored: the order on disk is all we know.
	old := []Folder{{Tracks: []Track{{Path: "/n/2.mp3"}, {Path: "/n/1.mp3"}}}}
	ApplyTrackOrder(old)
	wantOrder(t, old[0].Tracks, "2.mp3", "1.mp3")
	SetTrackOrder(OrderByFileName)
	ApplyTrackOrder(old)
	wantOrder(t, old[0].Tracks, "1.mp3", "2.mp3")
}

func TestMetadataAlbumsUseTheFileNameBehindTheTags(t *testing.T) {
	useTrackOrder(t, OrderByFileName)
	album := func(title, track string) string {
		frames := [][]byte{id3TextFrame("TIT2", title), id3TextFrame("TALB", "Box")}
		if track != "" {
			frames = append(frames, id3TextFrame("TRCK", track))
		}
		return string(taggedMP3Bytes(frames...))
	}
	lib, _ := scanOne(t, map[string]string{
		"CD1/01.mp3": album("Zoo", ""), "CD1/02.mp3": album("Affe", ""), "CD2/01.mp3": album("Bär", ""), "CD2/02.mp3": album("Erster", "1")})
	f, ok := lib.Folder(lib.Metadata.Albums[0].FolderID)
	if !ok {
		t.Fatal("album missing")
	}
	got := []string{}
	for _, track := range f.Tracks {
		got = append(got, track.Title)
	}
	if want := []string{"Erster", "Zoo", "Affe", "Bär"}; !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}
}

func TestLegacyTrackIDFollowsTheFormerTitleOrder(t *testing.T) {
	useTrackOrder(t, OrderByTags)
	lib, _ := scanOne(t, map[string]string{"A/01 Start.mp3": tagged("Start", "", ""), "A/02 Abenteuer.mp3": tagged("Abenteuer", "", "")})
	for _, order := range []TrackOrder{OrderByTags, OrderByFileName} {
		SetTrackOrder(order)
		ApplyTrackOrder(lib.Folders)
		f := lib.Folders[0]
		if id, ok := LegacyTrackID(f, 0); !ok || id != f.Tracks[1].ID {
			t.Fatal("index 0 was the alphabetically first title")
		}
	}
	if _, ok := LegacyTrackID(lib.Folders[0], 2); ok {
		t.Fatal("index outside the folder accepted")
	}
}
