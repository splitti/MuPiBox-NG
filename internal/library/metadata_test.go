package library

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func id3Synchsafe(n int) []byte {
	return []byte{byte((n >> 21) & 0x7f), byte((n >> 14) & 0x7f), byte((n >> 7) & 0x7f), byte(n & 0x7f)}
}

func id3TextFrame(id, value string) []byte {
	payload := append([]byte{3}, []byte(value)...)
	frame := make([]byte, 10)
	copy(frame[:4], id)
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	return append(frame, payload...)
}

func id3TXXX(description, value string) []byte {
	payload := []byte{3}
	payload = append(payload, []byte(description)...)
	payload = append(payload, 0)
	payload = append(payload, []byte(value)...)
	frame := make([]byte, 10)
	copy(frame[:4], "TXXX")
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	return append(frame, payload...)
}

func writeTaggedMP3(t *testing.T, path string, frames ...[]byte) {
	t.Helper()
	var body bytes.Buffer
	for _, frame := range frames {
		body.Write(frame)
	}
	header := []byte{'I', 'D', '3', 3, 0, 0}
	header = append(header, id3Synchsafe(body.Len())...)
	if err := os.WriteFile(path, append(header, body.Bytes()...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func vorbisCommentBlock(comments ...string) []byte {
	var raw bytes.Buffer
	vendor := []byte("MuPiBox test")
	_ = binary.Write(&raw, binary.LittleEndian, uint32(len(vendor)))
	raw.Write(vendor)
	_ = binary.Write(&raw, binary.LittleEndian, uint32(len(comments)))
	for _, comment := range comments {
		_ = binary.Write(&raw, binary.LittleEndian, uint32(len(comment)))
		raw.WriteString(comment)
	}
	return raw.Bytes()
}

func writeTaggedFLAC(t *testing.T, path string, comments ...string) {
	t.Helper()
	block := vorbisCommentBlock(comments...)
	raw := []byte("fLaC")
	raw = append(raw, 0x84, byte(len(block)>>16), byte(len(block)>>8), byte(len(block)))
	raw = append(raw, block...)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPhase28ID3AndVorbisMetadataBuildArtistAlbumSeriesViews(t *testing.T) {
	root := t.TempDir()
	albumDir := filepath.Join(root, "Loose MP3s")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaggedMP3(t, filepath.Join(albumDir, "track-2.mp3"),
		id3TextFrame("TIT2", "Second"), id3TextFrame("TPE1", "The Artist"),
		id3TextFrame("TALB", "The Album"), id3TextFrame("TRCK", "2/2"),
		id3TextFrame("TIT1", "Radio Play Series"), id3TXXX("EPISODENUMBER", "7"),
	)
	writeTaggedFLAC(t, filepath.Join(albumDir, "track-1.flac"),
		"TITLE=First", "ARTIST=The Artist", "ALBUM=The Album", "TRACKNUMBER=1", "SERIES=Radio Play Series", "EPISODENUMBER=7",
	)

	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("physical folders=%d %#v", len(lib.Folders), lib.Folders)
	}
	folder := lib.Folders[0]
	if folder.Tracks[0].Title != "First" || folder.Tracks[1].Title != "Second" {
		t.Fatalf("embedded titles/track order not applied: %#v", folder.Tracks)
	}
	if got := folder.Tracks[0].Metadata.Artist; got != "The Artist" {
		t.Fatalf("artist=%q", got)
	}
	if len(lib.Metadata.Artists) != 1 || len(lib.Metadata.Artists[0].Albums) != 1 {
		t.Fatalf("artist hierarchy=%#v", lib.Metadata.Artists)
	}
	album := lib.Metadata.Artists[0].Albums[0]
	if album.Name != "The Album" || album.TrackCount != 2 {
		t.Fatalf("album=%#v", album)
	}
	virtual, ok := lib.Folder(album.FolderID)
	if !ok || len(virtual.Tracks) != 2 || virtual.Tracks[0].Title != "First" {
		t.Fatalf("metadata album playback folder=%#v ok=%v", virtual, ok)
	}
	if len(lib.Metadata.Series) != 1 || lib.Metadata.Series[0].Name != "Radio Play Series" || len(lib.Metadata.Series[0].Episodes) != 1 {
		t.Fatalf("series hierarchy=%#v", lib.Metadata.Series)
	}
	if lib.Metadata.Series[0].Episodes[0].Number != 7 {
		t.Fatalf("episode number=%d", lib.Metadata.Series[0].Episodes[0].Number)
	}
}

func TestPhase28LocalM3UAndPLSPlaylistsPreserveOrderAndStayInsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"A/01.mp3", "B/02.mp3"} {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m3u := "#EXTM3U\nB/02.mp3\nA/01.mp3\nhttps://example.invalid/stream\n" + outside + "\nB/02.mp3\n"
	if err := os.WriteFile(filepath.Join(root, "Road Trip.m3u8"), []byte(m3u), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	pls := "[playlist]\nFile2=../B/02.mp3\nFile1=../A/01.mp3\nNumberOfEntries=2\n"
	if err := os.WriteFile(filepath.Join(root, "Lists", "Ordered.pls"), []byte(pls), 0o644); err != nil {
		t.Fatal(err)
	}

	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	playlists := []Folder{}
	for _, folder := range lib.Folders {
		if folder.Kind == "playlist" {
			playlists = append(playlists, folder)
		}
	}
	if len(playlists) != 2 {
		t.Fatalf("playlists=%d %#v", len(playlists), playlists)
	}
	var road, ordered Folder
	for _, playlist := range playlists {
		switch playlist.Name {
		case "Road Trip":
			road = playlist
		case "Ordered":
			ordered = playlist
		}
	}
	if len(road.Tracks) != 3 || filepath.Base(road.Tracks[0].Path) != "02.mp3" || filepath.Base(road.Tracks[1].Path) != "01.mp3" || filepath.Base(road.Tracks[2].Path) != "02.mp3" {
		t.Fatalf("m3u order/filter=%#v", road.Tracks)
	}
	if len(ordered.Tracks) != 2 || filepath.Base(ordered.Tracks[0].Path) != "01.mp3" || filepath.Base(ordered.Tracks[1].Path) != "02.mp3" {
		t.Fatalf("pls numeric order=%#v", ordered.Tracks)
	}
	if resolved, ok := lib.Folder(road.ID); !ok || resolved.Kind != "playlist" {
		t.Fatalf("playlist not playable through Folder lookup: %#v ok=%v", resolved, ok)
	}
}

func TestPhase28OggOpusVorbisCommentsAreParsed(t *testing.T) {
	comments := vorbisCommentBlock("TITLE=Episode", "ARTIST=Speaker", "ALBUM=Season 1", "SERIES=Adventure", "EPISODENUMBER=3")
	packet := append([]byte("OpusTags"), comments...)
	if len(packet) >= 255 {
		t.Fatalf("test packet unexpectedly too large: %d", len(packet))
	}
	header := make([]byte, 27)
	copy(header[:4], []byte("OggS"))
	header[4] = 0
	header[26] = 1
	raw := append(header, byte(len(packet)))
	raw = append(raw, packet...)
	path := filepath.Join(t.TempDir(), "episode.opus")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	meta := readMediaMetadata(path, ".opus", -1)
	if meta.Title != "Episode" || meta.Artist != "Speaker" || meta.Album != "Season 1" || meta.Series != "Adventure" || meta.EpisodeNumber != 3 {
		t.Fatalf("opus metadata=%#v", meta)
	}
}

func TestPhase28ID3UTF16LEKeepsFinalCharacter(t *testing.T) {
	// Real-world ID3v2.3 text frames often contain UTF-16LE+BOM without a
	// trailing NUL. The low byte/high byte pattern means the final ASCII code
	// unit ends in 0x00; byte-level TrimRight must never remove that half-unit.
	raw := []byte{1, 0xff, 0xfe, 'D', 0, 'a', 0, 's', 0, ' ', 0, 'D', 0, 'o', 0, 'r', 0, 'f', 0}
	if got := decodeID3Text(raw); got != "Das Dorf" {
		t.Fatalf("UTF-16LE text truncated: %q", got)
	}
}
