package library

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var testJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0x42}, 2048)...)

func id3APICWithImage(image []byte) []byte {
	payload := append([]byte{0}, []byte("image/jpeg\x00")...)
	payload = append(payload, 3)                      // front cover
	payload = append(payload, []byte("Cover\x00")...) // latin-1 description
	payload = append(payload, image...)
	frame := make([]byte, 10)
	copy(frame[:4], "APIC")
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	return append(frame, payload...)
}

func slowScanTags(t *testing.T, delay time.Duration) {
	t.Helper()
	previousRead, previousInterval, previousTick := readScanTags, scanPartialInterval, scanHousekeepingTick
	readScanTags = func(shard *metadataShard, key, path, ext string, info fs.FileInfo) MediaMetadata {
		time.Sleep(delay)
		return shard.read(key, path, ext, info)
	}
	scanPartialInterval, scanHousekeepingTick = 10*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		readScanTags, scanPartialInterval, scanHousekeepingTick = previousRead, previousInterval, previousTick
	})
}

// Completed folders are handed out while the scan still runs, already with
// their tags and final order; the root folder (open until the end) is not.
func TestScanPublishesCompletedFoldersBeforeTheScanEnds(t *testing.T) {
	slowScanTags(t, 15*time.Millisecond)
	root := t.TempDir()
	writeTaggedMP3(t, filepath.Join(root, "root.mp3"), id3TextFrame("TIT2", "Wurzel"))
	for d := 0; d < 4; d++ {
		dir := filepath.Join(root, fmt.Sprintf("Buch %d", d))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 6; i++ {
			writeTaggedMP3(t, filepath.Join(dir, fmt.Sprintf("f%d.mp3", i)),
				id3TextFrame("TIT2", fmt.Sprintf("Kapitel %d", 6-i)), id3TextFrame("TRCK", fmt.Sprint(6-i)))
		}
	}
	var mu sync.Mutex
	partial := map[string]Folder{}
	scanRunning := true
	var earlyFolders int
	lib, err := ScanExternalWithOptions(SourceRoot{ID: "nas:p", Root: root, Provider: "nas"}, ScanOptions{
		Partial: func(roots []string, folders []Folder) {
			mu.Lock()
			defer mu.Unlock()
			if len(roots) != 1 {
				t.Errorf("roots=%v", roots)
			}
			for _, folder := range folders {
				if _, twice := partial[folder.ID]; twice {
					t.Errorf("folder %s emitted twice", folder.Relative)
				}
				partial[folder.ID] = folder
				if scanRunning {
					earlyFolders++
				}
			}
		},
	})
	mu.Lock()
	scanRunning = false
	mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if earlyFolders == 0 {
		t.Fatal("no folder became available before the scan finished")
	}
	final := map[string]Folder{}
	for _, folder := range lib.Folders {
		final[folder.ID] = folder
	}
	for id, early := range partial {
		if early.Relative == "." {
			t.Fatal("root folder emitted before the walk finished")
		}
		done := final[id]
		if len(early.Tracks) != len(done.Tracks) {
			t.Fatalf("%s: partial %d tracks, final %d", early.Relative, len(early.Tracks), len(done.Tracks))
		}
		for i := range early.Tracks {
			if early.Tracks[i].Title != done.Tracks[i].Title || early.Tracks[i].Title != fmt.Sprintf("Kapitel %d", i+1) {
				t.Fatalf("%s[%d]: partial %q final %q", early.Relative, i, early.Tracks[i].Title, done.Tracks[i].Title)
			}
		}
	}
}

func TestM4BAudiobookIsIndexedWithTagsAndCover(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Hörbuch")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "buch.m4b")
	if err := os.WriteFile(path, mp4WithTags("Tintenherz", 3, testJPEG), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := ScanExternal(SourceRoot{ID: "nas:m", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 || len(lib.Folders[0].Tracks) != 1 {
		t.Fatalf("folders=%+v", lib.Folders)
	}
	folder := lib.Folders[0]
	track := folder.Tracks[0]
	if track.Title != "Tintenherz" || track.Metadata.TrackNumber != 3 || !track.Metadata.EmbeddedPicture {
		t.Fatalf("track=%+v", track)
	}
	if folder.Cover != "/api/cover/"+folder.ID || folder.EmbeddedCoverPath != path || folder.CoverPath != "" {
		t.Fatalf("folder cover=%q embedded=%q path=%q", folder.Cover, folder.EmbeddedCoverPath, folder.CoverPath)
	}
	data, contentType, err := ReadEmbeddedPicture(path, 1<<20)
	if err != nil || contentType != "image/jpeg" || !bytes.Equal(data, testJPEG) {
		t.Fatalf("picture err=%v type=%q len=%d", err, contentType, len(data))
	}
}

func TestEmbeddedPictureDetectedButReadOnlyOnDemand(t *testing.T) {
	root := t.TempDir()
	withImage := filepath.Join(root, "mit-bild")
	withFile := filepath.Join(root, "mit-datei")
	for _, dir := range []string{withImage, withFile} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTaggedMP3(t, filepath.Join(dir, "a.mp3"), id3TextFrame("TIT2", "A"), id3APICWithImage(testJPEG))
	}
	if err := os.WriteFile(filepath.Join(withFile, "cover.jpg"), testJPEG, 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := ScanExternal(SourceRoot{ID: "nas:e", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range lib.Folders {
		switch folder.Relative {
		case "mit-bild":
			if folder.EmbeddedCoverPath == "" || folder.CoverPath != "" || folder.Cover != "/api/cover/"+folder.ID {
				t.Fatalf("embedded folder: %+v", folder)
			}
			data, contentType, err := ReadEmbeddedPicture(folder.EmbeddedCoverPath, 1<<20)
			if err != nil || contentType != "image/jpeg" || !bytes.Equal(data, testJPEG) {
				t.Fatalf("mp3 picture err=%v type=%q", err, contentType)
			}
		case "mit-datei":
			if folder.EmbeddedCoverPath != "" || filepath.Base(folder.CoverPath) != "cover.jpg" {
				t.Fatalf("image file must win: %+v", folder)
			}
		}
	}
	if _, _, err := ReadEmbeddedPicture(filepath.Join(withImage, "a.mp3"), 100); err == nil {
		t.Fatal("picture above the size limit must be rejected")
	}
}

func TestFLACPictureBlockIsDetectedAndRead(t *testing.T) {
	var picture bytes.Buffer
	write32 := func(v int) { _ = binary.Write(&picture, binary.BigEndian, uint32(v)) }
	write32(3)
	write32(len("image/jpeg"))
	picture.WriteString("image/jpeg")
	write32(0)
	write32(1)
	write32(1)
	write32(24)
	write32(0)
	write32(len(testJPEG))
	picture.Write(testJPEG)
	var file bytes.Buffer
	file.WriteString("fLaC")
	block := picture.Bytes()
	file.Write([]byte{0x80 | 6, byte(len(block) >> 16), byte(len(block) >> 8), byte(len(block))})
	file.Write(block)
	path := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(path, file.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if meta := readMediaMetadata(path, ".flac", -1); !meta.EmbeddedPicture {
		t.Fatalf("meta=%+v", meta)
	}
	data, contentType, err := ReadEmbeddedPicture(path, 1<<20)
	if err != nil || contentType != "image/jpeg" || !bytes.Equal(data, testJPEG) {
		t.Fatalf("flac picture err=%v type=%q", err, contentType)
	}
}

func mp4Box(typ string, payload ...[]byte) []byte {
	var body bytes.Buffer
	for _, part := range payload {
		body.Write(part)
	}
	header := make([]byte, 8)
	binary.BigEndian.PutUint32(header[:4], uint32(8+body.Len()))
	copy(header[4:], typ)
	return append(header, body.Bytes()...)
}

func mp4Data(kind uint32, value []byte) []byte {
	head := make([]byte, 8)
	binary.BigEndian.PutUint32(head[:4], kind)
	return mp4Box("data", head, value)
}

// mp4WithTags builds ftyp, a large mdat before moov (non-faststart layout)
// and moov/udta/meta/ilst with title, track number and cover.
func mp4WithTags(title string, track int, cover []byte) []byte {
	trkn := make([]byte, 8)
	binary.BigEndian.PutUint16(trkn[2:4], uint16(track))
	ilst := mp4Box("ilst",
		mp4Box("\xa9nam", mp4Data(1, []byte(title))),
		mp4Box("trkn", mp4Data(0, trkn)),
		mp4Box("covr", mp4Data(13, cover)))
	hdlr := mp4Box("hdlr", make([]byte, 25))
	meta := mp4Box("meta", []byte{0, 0, 0, 0}, hdlr, ilst)
	moov := mp4Box("moov", mp4Box("mvhd", make([]byte, 100)), mp4Box("udta", meta))
	return append(append(mp4Box("ftyp", []byte("M4B "), make([]byte, 4)), mp4Box("mdat", make([]byte, 64<<10))...), moov...)
}

// Truncated or corrupt files (interrupted NAS copies) must never panic the
// scan or the cover queue.
func TestTagAndPictureReadersSurviveTruncatedFiles(t *testing.T) {
	var mp3 bytes.Buffer
	mp3.Write([]byte{'I', 'D', '3', 3, 0, 0})
	frames := append(id3TextFrame("TIT2", "Titel"), id3APICWithImage(testJPEG)...)
	mp3.Write(id3Synchsafe(len(frames)))
	mp3.Write(frames)
	files := map[string][]byte{".mp3": mp3.Bytes(), ".m4b": mp4WithTags("Buch", 1, testJPEG)}
	dir := t.TempDir()
	for ext, full := range files {
		for cut := 0; cut < len(full); cut += 97 {
			path := filepath.Join(dir, fmt.Sprintf("cut-%d%s", cut, ext))
			corrupt := append([]byte(nil), full[:cut]...)
			if len(corrupt) > 40 {
				corrupt[len(corrupt)/2] ^= 0xFF
			}
			if err := os.WriteFile(path, corrupt, 0o644); err != nil {
				t.Fatal(err)
			}
			_ = readMediaMetadata(path, ext, -1)
			_, _, _ = ReadEmbeddedPicture(path, 1<<20)
		}
	}
}

func TestScanSkipsNASRecycleBinsAndThumbnailFolders(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"Album", "@Recycle/Altes Album", "Album/@eaDir/01.mp3", "#recycle", "$RECYCLE.BIN"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTaggedMP3(t, filepath.Join(root, "Album", "01.mp3"), id3TextFrame("TIT2", "Echt"))
	writeTaggedMP3(t, filepath.Join(root, "Album", "@eaDir", "01.mp3", "SYNOAUDIO.mp3"), id3TextFrame("TIT2", "Vorschau"))
	writeTaggedMP3(t, filepath.Join(root, "@Recycle", "Altes Album", "geloescht.mp3"), id3TextFrame("TIT2", "Gelöscht"))
	writeTaggedMP3(t, filepath.Join(root, "#recycle", "x.mp3"), id3TextFrame("TIT2", "Gelöscht"))
	writeTaggedMP3(t, filepath.Join(root, "$RECYCLE.BIN", "y.mp3"), id3TextFrame("TIT2", "Gelöscht"))
	lib, err := ScanExternal(SourceRoot{ID: "nas:s", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 || lib.Folders[0].Relative != "Album" || len(lib.Folders[0].Tracks) != 1 || lib.Folders[0].Tracks[0].Title != "Echt" {
		t.Fatalf("system folders must be skipped: %+v", lib.Folders)
	}
	// An explicitly selected root is never skipped, whatever its name.
	if lib, err := ScanExternal(SourceRoot{ID: "nas:r", Root: filepath.Join(root, "@Recycle"), Provider: "nas"}); err != nil || len(lib.Folders) != 1 {
		t.Fatalf("selected root skipped: %v %+v", err, lib)
	}
}

func TestScanSkipsTreesMarkedNoMediaOrImmich(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"Album", "Immich/thumbs/ab/cd", "Privat/Sprachnotizen"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTaggedMP3(t, filepath.Join(root, "Album", "01.mp3"), id3TextFrame("TIT2", "Echt"))
	writeTaggedMP3(t, filepath.Join(root, "Immich", "thumbs", "ab", "cd", "x.mp3"), id3TextFrame("TIT2", "Immich"))
	writeTaggedMP3(t, filepath.Join(root, "Privat", "Sprachnotizen", "y.mp3"), id3TextFrame("TIT2", "Privat"))
	for _, marker := range []string{"Immich/thumbs/.immich", "Privat/.nomedia"} {
		if err := os.WriteFile(filepath.Join(root, marker), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := ScanExternal(SourceRoot{ID: "nas:n", Root: root, Provider: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 || lib.Folders[0].Relative != "Album" {
		t.Fatalf("marked trees must be skipped: %+v", lib.Folders)
	}
	// A marker directly in an explicitly selected root does not empty it.
	if err := os.WriteFile(filepath.Join(root, ".nomedia"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if lib, err := ScanExternal(SourceRoot{ID: "nas:n", Root: root, Provider: "nas"}); err != nil || len(lib.Folders) != 1 {
		t.Fatalf("selected root emptied by its marker: %v %+v", err, lib)
	}
}
