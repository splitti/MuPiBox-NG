package library

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
)

// MediaMetadata contains the small, provider-neutral subset of embedded tags
// the local-library UX needs. Empty fields are intentional: folder browsing
// remains the fallback whenever a file has no useful tags.
type MediaMetadata struct {
	Title         string `json:"title,omitempty"`
	Artist        string `json:"artist,omitempty"`
	AlbumArtist   string `json:"album_artist,omitempty"`
	Album         string `json:"album,omitempty"`
	Series        string `json:"series,omitempty"`
	Genre         string `json:"genre,omitempty"`
	TrackNumber   int    `json:"track_number,omitempty"`
	DiscNumber    int    `json:"disc_number,omitempty"`
	EpisodeNumber int    `json:"episode_number,omitempty"`
	// EmbeddedPicture records that the file carries cover art. Only the
	// frame/block header is seen during the scan; the image itself is read
	// later (background queue or on first request), see ReadEmbeddedPicture.
	EmbeddedPicture bool `json:"embedded_picture,omitempty"`
}

// readMediaMetadata reads the tags of path. size is the already known file
// size (from the directory walk); a negative value means unknown.
func readMediaMetadata(path, ext string, size int64) MediaMetadata {
	ext = strings.ToLower(ext)
	var meta MediaMetadata
	switch ext {
	case ".mp3":
		meta = readID3Metadata(path, size)
	case ".wav":
		meta = readWAVMetadata(path, size)
	case ".flac":
		meta = readFLACMetadata(path)
	case ".ogg", ".opus":
		meta = readOggMetadata(path)
	case ".m4a", ".m4b":
		meta = readMP4Metadata(path, size)
	}
	return normalizeMediaMetadata(meta)
}

func normalizeMediaMetadata(meta MediaMetadata) MediaMetadata {
	meta.Title = strings.TrimSpace(meta.Title)
	meta.Artist = strings.TrimSpace(meta.Artist)
	meta.AlbumArtist = strings.TrimSpace(meta.AlbumArtist)
	meta.Album = strings.TrimSpace(meta.Album)
	meta.Series = strings.TrimSpace(meta.Series)
	meta.Genre = strings.TrimSpace(meta.Genre)
	return meta
}

func parseTagNumber(value string) int {
	value = strings.TrimSpace(value)
	if before, _, ok := strings.Cut(value, "/"); ok {
		value = before
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	n, _ := strconv.Atoi(value)
	if n < 0 {
		return 0
	}
	return n
}

func synchsafe32(b []byte) int {
	if len(b) < 4 {
		return 0
	}
	return int(b[0]&0x7f)<<21 | int(b[1]&0x7f)<<14 | int(b[2]&0x7f)<<7 | int(b[3]&0x7f)
}

// id3ChunkSize is the read granularity for ID3v2 tags. The text frames of a
// typical tag fit into the first chunk; a large embedded picture is skipped
// with the next positioned read instead of being transferred (on a NAS each
// 300 KB cover per file used to dominate the whole library scan).
const id3ChunkSize = 4 << 10

// id3MaxTextFrame bounds a single text frame that is read into memory.
const id3MaxTextFrame = 1 << 20

// id3Window serves positioned reads of a tag from one buffered chunk.
type id3Window struct {
	r     io.ReaderAt
	end   int64 // first byte after the tag
	start int64
	buf   []byte
}

func (w *id3Window) bytes(offset int64, n int) ([]byte, bool) {
	if n < 0 || offset < 0 || offset+int64(n) > w.end {
		return nil, false
	}
	if offset >= w.start && offset+int64(n) <= w.start+int64(len(w.buf)) {
		return w.buf[offset-w.start : offset-w.start+int64(n)], true
	}
	size := int64(n)
	if size < id3ChunkSize {
		size = id3ChunkSize
	}
	if offset+size > w.end {
		size = w.end - offset
	}
	buf := make([]byte, size)
	read, err := w.r.ReadAt(buf, offset)
	if read < n || (err != nil && err != io.EOF) {
		return nil, false
	}
	w.start, w.buf = offset, buf[:read]
	return w.buf[:n], true
}

// id3PictureFrame reports an attached picture (ID3v2.3/2.4 APIC, v2.2 PIC).
func id3PictureFrame(frameID string) bool {
	id := strings.ToUpper(strings.TrimSpace(frameID))
	return id == "APIC" || id == "PIC"
}

// id3FrameWanted mirrors applyID3Frame: only text frames carry used values.
func id3FrameWanted(frameID string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(frameID)), "T")
}

func readID3Metadata(path string, size int64) MediaMetadata {
	f, err := os.Open(path)
	if err != nil {
		return MediaMetadata{}
	}
	defer f.Close()
	adviseRandomAccess(f)
	if size < 0 {
		info, statErr := f.Stat()
		if statErr != nil {
			return MediaMetadata{}
		}
		size = info.Size()
	}
	meta := readID3v2(f, size)
	// ID3v1 is a conservative fallback for old MP3 libraries. Never replace a
	// richer v2 value with the fixed-width legacy equivalent, and skip the
	// extra read at the end of the file when v2 already supplied every field.
	if size >= 128 && (meta.Title == "" || meta.Artist == "" || meta.Album == "" || meta.TrackNumber == 0) {
		v1 := make([]byte, 128)
		if _, err := f.ReadAt(v1, size-128); err == nil && string(v1[:3]) == "TAG" {
			if meta.Title == "" {
				meta.Title = trimID3v1(v1[3:33])
			}
			if meta.Artist == "" {
				meta.Artist = trimID3v1(v1[33:63])
			}
			if meta.Album == "" {
				meta.Album = trimID3v1(v1[63:93])
			}
			if meta.TrackNumber == 0 && v1[125] == 0 && v1[126] != 0 {
				meta.TrackNumber = int(v1[126])
			}
		}
	}
	return meta
}

func trimID3v1(raw []byte) string {
	return strings.TrimSpace(strings.TrimRight(string(raw), "\x00 "))
}

// readID3v2 parses the ID3v2 tag at the start of r. Frames that cannot carry
// a used value (pictures, private data, ...) are skipped by offset, so only
// the frame headers and the small text frames are actually read.
func readID3v2(r io.ReaderAt, fileSize int64) MediaMetadata {
	var meta MediaMetadata
	if fileSize < 10 {
		return meta
	}
	w := &id3Window{r: r, end: fileSize}
	header, ok := w.bytes(0, 10)
	if !ok || string(header[:3]) != "ID3" {
		return meta
	}
	version, flags := int(header[3]), header[5]
	tagSize := int64(synchsafe32(header[6:10]))
	if tagSize <= 0 || 10+tagSize > fileSize {
		return meta
	}
	w.end = 10 + tagSize
	parseID3v2Frames(w, 10, version, flags, &meta)
	return meta
}

func parseID3v2Frames(w *id3Window, base int64, version int, flags byte, meta *MediaMetadata) {
	forEachID3v2Frame(w, base, version, flags, func(frameID string, payloadAt, size int64, _ byte) bool {
		if id3PictureFrame(frameID) {
			meta.EmbeddedPicture = true
		} else if id3FrameWanted(frameID) && size <= id3MaxTextFrame {
			payload, ok := w.bytes(payloadAt, int(size))
			if !ok {
				return false
			}
			applyID3Frame(frameID, payload, meta)
		}
		return true
	})
}

// forEachID3v2Frame walks the frame headers of a tag; fn decides which
// payloads are actually read. formatFlags is the second frame flag byte
// (ID3v2.3/2.4 only).
func forEachID3v2Frame(w *id3Window, base int64, version int, flags byte, fn func(frameID string, payloadAt, size int64, formatFlags byte) bool) {
	pos := base
	if flags&0x40 != 0 { // extended header
		if ext, ok := w.bytes(base, 4); ok {
			var skip int64
			if version == 4 {
				skip = int64(synchsafe32(ext))
			} else {
				skip = int64(binary.BigEndian.Uint32(ext)) + 4
			}
			if skip > 0 && base+skip <= w.end {
				pos = base + skip
			}
		}
	}
	headerSize := int64(10)
	if version == 2 {
		headerSize = 6
	}
	for pos < w.end {
		header, ok := w.bytes(pos, int(headerSize))
		if !ok {
			break
		}
		var frameID string
		var size int64
		var formatFlags byte
		if version == 2 {
			frameID = string(header[:3])
			size = int64(header[3])<<16 | int64(header[4])<<8 | int64(header[5])
		} else {
			frameID = string(header[:4])
			if version == 4 {
				size = int64(synchsafe32(header[4:8]))
			} else {
				size = int64(binary.BigEndian.Uint32(header[4:8]))
			}
			formatFlags = header[9]
		}
		if strings.Trim(frameID, "\x00") == "" || size <= 0 || pos+headerSize+size > w.end {
			break
		}
		if !fn(frameID, pos+headerSize, size, formatFlags) {
			break
		}
		pos += headerSize + size
	}
}

func applyID3Frame(frameID string, payload []byte, meta *MediaMetadata) {
	if len(payload) == 0 {
		return
	}
	id := strings.ToUpper(strings.TrimSpace(frameID))
	if id == "TXXX" || id == "TXX" {
		description, value := decodeID3UserText(payload)
		applyTextTag(description, value, meta)
		return
	}
	if !strings.HasPrefix(id, "T") {
		return
	}
	value := decodeID3Text(payload)
	switch id {
	case "TIT2", "TT2":
		meta.Title = firstNonEmpty(meta.Title, value)
	case "TPE1", "TP1":
		meta.Artist = firstNonEmpty(meta.Artist, value)
	case "TPE2", "TP2":
		meta.AlbumArtist = firstNonEmpty(meta.AlbumArtist, value)
	case "TALB", "TAL":
		meta.Album = firstNonEmpty(meta.Album, value)
	case "TIT1", "TT1", "GRP1":
		meta.Series = firstNonEmpty(meta.Series, value)
	case "TCON", "TCO":
		meta.Genre = firstNonEmpty(meta.Genre, value)
	case "TRCK", "TRK":
		if meta.TrackNumber == 0 {
			meta.TrackNumber = parseTagNumber(value)
		}
	case "TPOS", "TPA":
		if meta.DiscNumber == 0 {
			meta.DiscNumber = parseTagNumber(value)
		}
	}
}

func firstNonEmpty(current, value string) string {
	if strings.TrimSpace(current) != "" {
		return current
	}
	return strings.TrimSpace(value)
}

func decodeID3Text(payload []byte) string {
	if len(payload) < 2 {
		return ""
	}
	return strings.TrimSpace(strings.Trim(decodeEncodedText(payload[0], payload[1:]), "\x00"))
}

func decodeID3UserText(payload []byte) (string, string) {
	if len(payload) < 2 {
		return "", ""
	}
	enc := payload[0]
	descRaw, valueRaw := splitEncodedField(enc, payload[1:])
	return strings.TrimSpace(decodeEncodedText(enc, descRaw)), strings.TrimSpace(decodeEncodedText(enc, valueRaw))
}

func splitEncodedField(enc byte, raw []byte) ([]byte, []byte) {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(raw); i += 2 {
			if raw[i] == 0 && raw[i+1] == 0 {
				return raw[:i], raw[i+2:]
			}
		}
		return raw, nil
	}
	if i := bytes.IndexByte(raw, 0); i >= 0 {
		return raw[:i], raw[i+1:]
	}
	return raw, nil
}

func decodeEncodedText(enc byte, raw []byte) string {
	switch enc {
	case 1: // UTF-16 with BOM
		// Do not byte-trim a UTF-16 value before decoding: every little-endian
		// ASCII code unit naturally ends in 0x00. Trimming those bytes first
		// turns the last code unit odd-length and silently drops its final
		// character (e.g. "Das Dorf" became "Das Dor" on real media).
		if len(raw) < 2 {
			return ""
		}
		if raw[0] == 0xff && raw[1] == 0xfe {
			return decodeUTF16(raw[2:], binary.LittleEndian)
		}
		if raw[0] == 0xfe && raw[1] == 0xff {
			return decodeUTF16(raw[2:], binary.BigEndian)
		}
		return decodeUTF16(raw, binary.BigEndian)
	case 2:
		return decodeUTF16(raw, binary.BigEndian)
	case 3:
		return string(bytes.TrimRight(raw, "\x00"))
	default: // ISO-8859-1: preserve byte values as Unicode code points.
		raw = bytes.TrimRight(raw, "\x00")
		runes := make([]rune, 0, len(raw))
		for _, b := range raw {
			runes = append(runes, rune(b))
		}
		return string(runes)
	}
}

func decodeUTF16(raw []byte, order binary.ByteOrder) string {
	if len(raw)%2 != 0 {
		raw = raw[:len(raw)-1]
	}
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, order.Uint16(raw[i:i+2]))
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}

func readFLACMetadata(path string) MediaMetadata {
	f, err := os.Open(path)
	if err != nil {
		return MediaMetadata{}
	}
	defer f.Close()
	header := make([]byte, 4)
	if _, err := io.ReadFull(f, header); err != nil || string(header) != "fLaC" {
		return MediaMetadata{}
	}
	var meta MediaMetadata
	for blocks := 0; blocks < 64; blocks++ {
		blockHeader := make([]byte, 4)
		if _, err := io.ReadFull(f, blockHeader); err != nil {
			break
		}
		last := blockHeader[0]&0x80 != 0
		typeID := blockHeader[0] & 0x7f
		size := int(blockHeader[1])<<16 | int(blockHeader[2])<<8 | int(blockHeader[3])
		if size < 0 || size > 8<<20 {
			break
		}
		if typeID == 6 {
			meta.EmbeddedPicture = true
		}
		if typeID == 4 {
			raw := make([]byte, size)
			if _, err := io.ReadFull(f, raw); err == nil {
				parseVorbisComments(raw, &meta)
			}
		} else if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
			break
		}
		if last {
			break
		}
	}
	return meta
}

func readOggMetadata(path string) MediaMetadata {
	var meta MediaMetadata
	if raw := readOggComments(path); raw != nil {
		parseVorbisComments(raw, &meta)
	}
	return meta
}

// readOggComments returns the Vorbis/Opus comment packet body (after its
// codec prefix) from the first pages of an Ogg file, or nil.
func readOggComments(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	reader := bufio.NewReader(io.LimitReader(f, 2<<20))
	var packet bytes.Buffer
	for page := 0; page < 64; page++ {
		header := make([]byte, 27)
		if _, err := io.ReadFull(reader, header); err != nil {
			break
		}
		if string(header[:4]) != "OggS" {
			break
		}
		segments := int(header[26])
		lace := make([]byte, segments)
		if _, err := io.ReadFull(reader, lace); err != nil {
			break
		}
		for _, segmentLen := range lace {
			chunk := make([]byte, int(segmentLen))
			if _, err := io.ReadFull(reader, chunk); err != nil {
				return nil
			}
			packet.Write(chunk)
			if segmentLen < 255 {
				raw := packet.Bytes()
				if bytes.HasPrefix(raw, []byte{3, 'v', 'o', 'r', 'b', 'i', 's'}) {
					return raw[7:]
				}
				if bytes.HasPrefix(raw, []byte("OpusTags")) {
					return raw[len("OpusTags"):]
				}
				packet.Reset()
			}
		}
	}
	return nil
}

func parseVorbisComments(raw []byte, meta *MediaMetadata) {
	forEachVorbisComment(raw, func(key, value string) bool {
		if upper := strings.ToUpper(strings.TrimSpace(key)); upper == "METADATA_BLOCK_PICTURE" || upper == "COVERART" {
			meta.EmbeddedPicture = true
			return true
		}
		applyTextTag(key, value, meta)
		return true
	})
}

func forEachVorbisComment(raw []byte, fn func(key, value string) bool) {
	if len(raw) < 8 {
		return
	}
	vendorLen := int(binary.LittleEndian.Uint32(raw[:4]))
	pos := 4 + vendorLen
	if vendorLen < 0 || pos+4 > len(raw) {
		return
	}
	count := int(binary.LittleEndian.Uint32(raw[pos : pos+4]))
	pos += 4
	if count > 4096 {
		return
	}
	for i := 0; i < count && pos+4 <= len(raw); i++ {
		n := int(binary.LittleEndian.Uint32(raw[pos : pos+4]))
		pos += 4
		if n < 0 || pos+n > len(raw) {
			return
		}
		entry := string(raw[pos : pos+n])
		pos += n
		if key, value, ok := strings.Cut(entry, "="); ok && !fn(key, value) {
			return
		}
	}
}

func applyTextTag(key, value string, meta *MediaMetadata) {
	key = strings.ToUpper(strings.TrimSpace(key))
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	switch key {
	case "TITLE":
		meta.Title = firstNonEmpty(meta.Title, value)
	case "ARTIST":
		meta.Artist = firstNonEmpty(meta.Artist, value)
	case "ALBUMARTIST", "ALBUM ARTIST":
		meta.AlbumArtist = firstNonEmpty(meta.AlbumArtist, value)
	case "ALBUM":
		meta.Album = firstNonEmpty(meta.Album, value)
	case "GROUPING", "SERIES", "SHOW", "PODCAST", "PODCASTNAME":
		meta.Series = firstNonEmpty(meta.Series, value)
	case "GENRE":
		meta.Genre = firstNonEmpty(meta.Genre, value)
	case "TRACKNUMBER", "TRACK":
		if meta.TrackNumber == 0 {
			meta.TrackNumber = parseTagNumber(value)
		}
	case "DISCNUMBER", "DISC":
		if meta.DiscNumber == 0 {
			meta.DiscNumber = parseTagNumber(value)
		}
	case "EPISODENUMBER", "EPISODE", "EPISODE_NUMBER":
		if meta.EpisodeNumber == 0 {
			meta.EpisodeNumber = parseTagNumber(value)
		}
	}
}

// Read WAV tags by skipping the PCM data chunk via positioned reads.
func readWAVMetadata(path string, size int64) MediaMetadata {
	f, err := os.Open(path)
	if err != nil {
		return MediaMetadata{}
	}
	defer f.Close()
	if size < 0 {
		st, e := f.Stat()
		if e != nil {
			return MediaMetadata{}
		}
		size = st.Size()
	}
	var riff [12]byte
	if _, e := f.ReadAt(riff[:], 0); e != nil || string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return MediaMetadata{}
	}
	end := min(size, int64(binary.LittleEndian.Uint32(riff[4:8]))+8)
	for pos, blocks := int64(12), 0; pos+8 <= end && blocks < 128; blocks++ {
		var h [8]byte
		if _, e := f.ReadAt(h[:], pos); e != nil {
			break
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		next := pos + 8 + n + (n & 1)
		if next > end {
			break
		}
		if (string(h[:4]) == "id3 " || string(h[:4]) == "ID3 ") && n <= 8<<20 {
			return readID3v2(io.NewSectionReader(f, pos+8, n), n)
		}
		pos = next
	}
	return MediaMetadata{}
}
