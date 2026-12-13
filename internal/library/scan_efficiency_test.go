package library

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
)

type countingReaderAt struct {
	r     *bytes.Reader
	bytes atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes.Add(int64(n))
	return n, err
}

func id3APICFrame(size int) []byte {
	payload := append([]byte{0}, []byte("image/jpeg\x00\x03\x00")...)
	payload = append(payload, bytes.Repeat([]byte{0xAB}, size)...)
	frame := make([]byte, 10)
	copy(frame[:4], "APIC")
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	return append(frame, payload...)
}

func taggedMP3Bytes(frames ...[]byte) []byte {
	var body bytes.Buffer
	for _, frame := range frames {
		body.Write(frame)
	}
	header := []byte{'I', 'D', '3', 3, 0, 0}
	header = append(header, id3Synchsafe(body.Len())...)
	return append(append(header, body.Bytes()...), bytes.Repeat([]byte{0xFF}, 4096)...)
}

// A large embedded cover used to be read completely for every MP3. On a NAS
// that dominated the scan (hundreds of KB per file for a few text frames).
func TestID3ReaderSkipsEmbeddedPictureByOffset(t *testing.T) {
	for name, frames := range map[string][][]byte{
		"picture-first": {id3APICFrame(600 << 10), id3TextFrame("TIT2", "Kapitel 88"), id3TextFrame("TRCK", "88")},
		"picture-last":  {id3TextFrame("TIT2", "Kapitel 88"), id3TextFrame("TRCK", "88"), id3APICFrame(600 << 10)},
	} {
		t.Run(name, func(t *testing.T) {
			raw := taggedMP3Bytes(frames...)
			reader := &countingReaderAt{r: bytes.NewReader(raw)}
			meta := readID3v2(reader, int64(len(raw)))
			if meta.Title != "Kapitel 88" || meta.TrackNumber != 88 {
				t.Fatalf("meta=%+v", meta)
			}
			if read := reader.bytes.Load(); read > 3*id3ChunkSize {
				t.Fatalf("read %d bytes of a %d byte tag; picture must be skipped", read, len(raw))
			}
		})
	}
}

// Tags above the former 4 MB whole-tag limit (huge embedded artwork) used
// to yield no metadata at all.
func TestID3ReaderParsesTextFramesBehindHugePicture(t *testing.T) {
	raw := taggedMP3Bytes(id3APICFrame(5<<20), id3TextFrame("TIT2", "Groß"))
	if meta := readID3v2(bytes.NewReader(raw), int64(len(raw))); meta.Title != "Groß" {
		t.Fatalf("meta=%+v", meta)
	}
}

func TestID3v1StillFillsFieldsMissingFromV2(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.mp3")
	raw := taggedMP3Bytes(id3TextFrame("TIT2", "V2 Titel"))
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[3:], "V1 Titel")
	copy(v1[63:], "V1 Album")
	v1[126] = 7
	if err := os.WriteFile(path, append(raw, v1...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{-1, int64(len(raw) + len(v1))} {
		meta := readMediaMetadata(path, ".mp3", size)
		if meta.Title != "V2 Titel" || meta.Album != "V1 Album" || meta.TrackNumber != 7 {
			t.Fatalf("size=%d meta=%+v", size, meta)
		}
	}
}

// Tags are read by concurrent workers; each result must land on its own
// track, and the track order still follows the tag track numbers.
func TestScanAppliesConcurrentlyReadTagsToTheirTracks(t *testing.T) {
	root := t.TempDir()
	const perFolder = 45
	for d := 0; d < 3; d++ {
		dir := filepath.Join(root, fmt.Sprintf("Buch %d", d))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < perFolder; i++ {
			// File names sort opposite to the tag track numbers.
			name := filepath.Join(dir, fmt.Sprintf("datei-%03d.mp3", i))
			writeTaggedMP3(t, name, id3TextFrame("TIT2", fmt.Sprintf("Buch %d Kapitel %d", d, perFolder-i)),
				id3TextFrame("TRCK", strconv.Itoa(perFolder-i)))
		}
	}
	var last ScanProgress
	lib, err := ScanExternalWithProgress(SourceRoot{ID: "nas:t", Root: root, Provider: "nas"}, func(p ScanProgress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if last.TagsQueued != 3*perFolder || last.TagsRead != last.TagsQueued || last.AudioFiles != 3*perFolder {
		t.Fatalf("progress=%+v", last)
	}
	for _, folder := range lib.Folders {
		if len(folder.Tracks) != perFolder {
			t.Fatalf("%s has %d tracks", folder.Name, len(folder.Tracks))
		}
		for i, track := range folder.Tracks {
			wantFile := fmt.Sprintf("datei-%03d.mp3", perFolder-1-i)
			wantTitle := fmt.Sprintf("%s Kapitel %d", folder.Name, i+1)
			if filepath.Base(track.Path) != wantFile || track.Title != wantTitle || track.Metadata.TrackNumber != i+1 {
				t.Fatalf("%s[%d]=%s %q %+v", folder.Name, i, filepath.Base(track.Path), track.Title, track.Metadata)
			}
		}
	}
}

func TestSecondScanReadsNoTagsFromUnchangedFiles(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "nas")
	if err := os.MkdirAll(filepath.Join(root, "Album"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		writeTaggedMP3(t, filepath.Join(root, "Album", fmt.Sprintf("%d.mp3", i)), id3TextFrame("TIT2", fmt.Sprintf("T%d", i)))
	}
	useCacheFile(t, filepath.Join(dir, "library-metadata.json"))
	scan := func() (ScanProgress, *Library) {
		var last ScanProgress
		lib, err := ScanExternalWithProgress(SourceRoot{ID: "nas:t", Root: root, Provider: "nas"}, func(p ScanProgress) { last = p })
		if err != nil {
			t.Fatal(err)
		}
		return last, lib
	}
	if first, _ := scan(); first.TagsQueued != 5 {
		t.Fatalf("first=%+v", first)
	}
	second, lib := scan()
	if second.TagsQueued != 0 || second.AudioFiles != 5 {
		t.Fatalf("second=%+v", second)
	}
	if lib.Folders[0].Tracks[0].Title != "T0" {
		t.Fatalf("cached title lost: %+v", lib.Folders[0].Tracks[0])
	}
}

// The scan picks folder covers from its own walk; the result must equal the
// standalone FindDirectoryCover used by artwork requests.
func TestScanDirectoryCoverMatchesFindDirectoryCover(t *testing.T) {
	root := t.TempDir()
	cases := map[string][]string{
		"preferred": {"b.jpg", "a.png", "Folder.JPG", "cover.png"},
		"natural":   {"z.jpg", "a 10.jpg", "a 9.jpg", ".hidden.jpg"},
		"none":      {"notes.txt"},
	}
	for dir, names := range cases {
		path := filepath.Join(root, dir)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTaggedMP3(t, filepath.Join(path, "track.mp3"), id3TextFrame("TIT2", dir))
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(path, name), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	lib, err := ScanExternal(SourceRoot{ID: "nas:c", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"preferred": "cover.png", "natural": "a 9.jpg", "none": ""}
	for _, folder := range lib.Folders {
		dir := filepath.Join(root, folder.Relative)
		if got, find := filepath.Base(folder.CoverPath), FindDirectoryCover(dir); folder.CoverPath != find {
			t.Fatalf("%s: scan cover %q, FindDirectoryCover %q", folder.Relative, folder.CoverPath, find)
		} else if want[folder.Relative] != "" && got != want[folder.Relative] {
			t.Fatalf("%s: cover %q, want %q", folder.Relative, got, want[folder.Relative])
		} else if want[folder.Relative] == "" && folder.CoverPath != "" {
			t.Fatalf("%s: unexpected cover %q", folder.Relative, folder.CoverPath)
		}
	}
}
