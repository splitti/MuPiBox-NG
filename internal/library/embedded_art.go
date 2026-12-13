package library

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoEmbeddedPicture means the file carries no usable JPEG/PNG cover.
var ErrNoEmbeddedPicture = errors.New("no embedded picture")

// mp4Atom is one box of an MP4/M4A/M4B file: [start, end) including its
// header, payload from dataStart.
type mp4Atom struct {
	typ              string
	start, dataStart int64
	end              int64
}

// mp4Children calls fn for every atom in [start, end). Large atoms such as
// mdat or the track sample tables are skipped by offset, never read.
func mp4Children(r io.ReaderAt, start, end int64, fn func(mp4Atom) bool) {
	pos := start
	for n := 0; pos+8 <= end && n < 4096; n++ {
		var h [16]byte
		if _, err := r.ReadAt(h[:8], pos); err != nil {
			return
		}
		size, header := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch size {
		case 1:
			if _, err := r.ReadAt(h[8:16], pos+8); err != nil {
				return
			}
			size, header = int64(binary.BigEndian.Uint64(h[8:16])), 16
		case 0:
			size = end - pos
		}
		if size < header || pos+size > end {
			return
		}
		if !fn(mp4Atom{typ: string(h[4:8]), start: pos, dataStart: pos + header, end: pos + size}) {
			return
		}
		pos += size
	}
}

func mp4Child(r io.ReaderAt, parent mp4Atom, typ string) (mp4Atom, bool) {
	start := parent.dataStart
	if parent.typ == "meta" {
		// ISO "meta" is a full box (4 bytes version/flags before its
		// children); QuickTime writes it as a plain container.
		var probe [8]byte
		if _, err := r.ReadAt(probe[:], parent.dataStart); err == nil && string(probe[4:8]) != "hdlr" {
			start += 4
		}
	}
	var found mp4Atom
	ok := false
	mp4Children(r, start, parent.end, func(a mp4Atom) bool {
		if a.typ == typ {
			found, ok = a, true
			return false
		}
		return true
	})
	return found, ok
}

// mp4ItemList locates moov/udta/meta/ilst (or moov/meta/ilst).
func mp4ItemList(r io.ReaderAt, size int64) (mp4Atom, bool) {
	root := mp4Atom{typ: "", dataStart: 0, end: size}
	moov, ok := mp4Child(r, root, "moov")
	if !ok {
		return mp4Atom{}, false
	}
	for _, path := range [][]string{{"udta", "meta", "ilst"}, {"meta", "ilst"}} {
		current, found := moov, true
		for _, typ := range path {
			if current, found = mp4Child(r, current, typ); !found {
				break
			}
		}
		if found {
			return current, true
		}
	}
	return mp4Atom{}, false
}

// mp4ItemData returns the well-known type and the value of an ilst item's
// first "data" atom, reading at most limit bytes of value.
func mp4ItemData(r io.ReaderAt, item mp4Atom, limit int64) (uint32, []byte, bool) {
	data, ok := mp4Child(r, item, "data")
	if !ok || data.end-data.dataStart < 8 {
		return 0, nil, false
	}
	var head [8]byte
	if _, err := r.ReadAt(head[:], data.dataStart); err != nil {
		return 0, nil, false
	}
	valueSize := data.end - data.dataStart - 8
	if valueSize > limit {
		return 0, nil, false
	}
	value := make([]byte, valueSize)
	if _, err := r.ReadAt(value, data.dataStart+8); err != nil && !(errors.Is(err, io.EOF) && valueSize == 0) {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(head[:4]) & 0x00ffffff, value, true
}

func readMP4Metadata(path string, size int64) MediaMetadata {
	var meta MediaMetadata
	f, err := os.Open(path)
	if err != nil {
		return meta
	}
	defer f.Close()
	adviseRandomAccess(f)
	if size < 0 {
		info, statErr := f.Stat()
		if statErr != nil {
			return meta
		}
		size = info.Size()
	}
	ilst, ok := mp4ItemList(f, size)
	if !ok {
		return meta
	}
	mp4Children(f, ilst.dataStart, ilst.end, func(item mp4Atom) bool {
		switch item.typ {
		case "covr":
			meta.EmbeddedPicture = true // the image is read on demand only
		case "trkn", "disk":
			if _, value, ok := mp4ItemData(f, item, 64); ok && len(value) >= 4 {
				number := int(binary.BigEndian.Uint16(value[2:4]))
				if item.typ == "trkn" && meta.TrackNumber == 0 {
					meta.TrackNumber = number
				} else if item.typ == "disk" && meta.DiscNumber == 0 {
					meta.DiscNumber = number
				}
			}
		case "\xa9nam", "\xa9ART", "aART", "\xa9alb", "\xa9gen", "\xa9grp":
			kind, value, ok := mp4ItemData(f, item, id3MaxTextFrame)
			if !ok || kind != 1 { // 1 = UTF-8
				return true
			}
			text := strings.TrimSpace(strings.TrimRight(string(value), "\x00"))
			switch item.typ {
			case "\xa9nam":
				meta.Title = firstNonEmpty(meta.Title, text)
			case "\xa9ART":
				meta.Artist = firstNonEmpty(meta.Artist, text)
			case "aART":
				meta.AlbumArtist = firstNonEmpty(meta.AlbumArtist, text)
			case "\xa9alb":
				meta.Album = firstNonEmpty(meta.Album, text)
			case "\xa9gen":
				meta.Genre = firstNonEmpty(meta.Genre, text)
			case "\xa9grp":
				meta.Series = firstNonEmpty(meta.Series, text)
			}
		}
		return true
	})
	return meta
}

// pictureContentType accepts only formats the Qt Quick UI decodes everywhere.
func pictureContentType(data []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg", true
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		return "image/png", true
	}
	return "", false
}

func checkedPicture(data []byte, maxBytes int64) ([]byte, string, error) {
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("embedded picture exceeds %d bytes", maxBytes)
	}
	contentType, ok := pictureContentType(data)
	if !ok {
		return nil, "", ErrNoEmbeddedPicture
	}
	return data, contentType, nil
}

// ReadEmbeddedPicture reads the cover art stored inside an audio file. It is
// meant for the low-priority cover queue or an explicit cover request, never
// for the library scan itself. Pictures larger than maxBytes are rejected.
func ReadEmbeddedPicture(path string, maxBytes int64) ([]byte, string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".ogg" || ext == ".opus" {
		return readOggPicture(path, maxBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	size := info.Size()
	switch ext {
	case ".mp3":
		return readID3Picture(f, size, maxBytes)
	case ".flac":
		return readFLACPicture(f, size, maxBytes)
	case ".m4a", ".m4b":
		return readMP4Picture(f, size, maxBytes)
	}
	return nil, "", ErrNoEmbeddedPicture
}

func readID3Picture(r io.ReaderAt, size, maxBytes int64) ([]byte, string, error) {
	w := &id3Window{r: r, end: size}
	header, ok := w.bytes(0, 10)
	if !ok || string(header[:3]) != "ID3" {
		return nil, "", ErrNoEmbeddedPicture
	}
	version, flags := int(header[3]), header[5]
	tagSize := int64(synchsafe32(header[6:10]))
	if tagSize <= 0 || 10+tagSize > size {
		return nil, "", ErrNoEmbeddedPicture
	}
	w.end = 10 + tagSize
	var best []byte
	bestIsFront := false
	var failure error = ErrNoEmbeddedPicture
	forEachID3v2Frame(w, 10, version, flags, func(frameID string, payloadAt, frameSize int64, formatFlags byte) bool {
		if !id3PictureFrame(frameID) {
			return true
		}
		if version == 4 && formatFlags&0x01 != 0 { // data length indicator
			payloadAt, frameSize = payloadAt+4, frameSize-4
		}
		if formatFlags&0x0E != 0 || frameSize <= 0 { // compressed/encrypted/unsynchronised
			return true
		}
		if frameSize > maxBytes+512 {
			failure = fmt.Errorf("embedded picture exceeds %d bytes", maxBytes)
			return true
		}
		payload := make([]byte, frameSize)
		if _, err := r.ReadAt(payload, payloadAt); err != nil {
			return true
		}
		picture, pictureType, ok := splitID3Picture(payload, version)
		if !ok {
			return true
		}
		if _, valid := pictureContentType(picture); !valid {
			return true
		}
		if best == nil || (pictureType == 3 && !bestIsFront) {
			best, bestIsFront = picture, pictureType == 3
		}
		return !bestIsFront // stop at the front cover
	})
	if best == nil {
		return nil, "", failure
	}
	return checkedPicture(best, maxBytes)
}

// splitID3Picture returns the image data and picture type of an APIC/PIC
// payload: encoding, MIME type (v2.2: 3-byte format), type, description.
func splitID3Picture(payload []byte, version int) ([]byte, byte, bool) {
	if len(payload) < 4 {
		return nil, 0, false
	}
	encoding := payload[0]
	pos := 1
	if version == 2 {
		pos += 3
	} else {
		end := bytes.IndexByte(payload[pos:], 0)
		if end < 0 {
			return nil, 0, false
		}
		pos += end + 1
	}
	if pos >= len(payload) {
		return nil, 0, false
	}
	pictureType := payload[pos]
	pos++
	if encoding == 1 || encoding == 2 { // UTF-16: double NUL on an even offset
		for ; pos+1 < len(payload); pos += 2 {
			if payload[pos] == 0 && payload[pos+1] == 0 {
				return payload[pos+2:], pictureType, true
			}
		}
		return nil, 0, false
	}
	end := bytes.IndexByte(payload[pos:], 0)
	if end < 0 {
		return nil, 0, false
	}
	return payload[pos+end+1:], pictureType, true
}

func readFLACPicture(r io.ReaderAt, size, maxBytes int64) ([]byte, string, error) {
	var magic [4]byte
	if _, err := r.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "fLaC" {
		return nil, "", ErrNoEmbeddedPicture
	}
	pos := int64(4)
	for blocks := 0; blocks < 64 && pos+4 <= size; blocks++ {
		var header [4]byte
		if _, err := r.ReadAt(header[:], pos); err != nil {
			break
		}
		last := header[0]&0x80 != 0
		blockSize := int64(header[1])<<16 | int64(header[2])<<8 | int64(header[3])
		if header[0]&0x7f == 6 {
			if blockSize > maxBytes+4096 {
				return nil, "", fmt.Errorf("embedded picture exceeds %d bytes", maxBytes)
			}
			block := make([]byte, blockSize)
			if _, err := r.ReadAt(block, pos+4); err == nil {
				if picture, ok := parseFLACPictureBlock(block); ok {
					return checkedPicture(picture, maxBytes)
				}
			}
		}
		if last {
			break
		}
		pos += 4 + blockSize
	}
	return nil, "", ErrNoEmbeddedPicture
}

// parseFLACPictureBlock returns the image data of a FLAC PICTURE block
// (also the payload of an Ogg METADATA_BLOCK_PICTURE comment).
func parseFLACPictureBlock(block []byte) ([]byte, bool) {
	read32 := func(pos int) (int, bool) {
		if pos+4 > len(block) {
			return 0, false
		}
		return int(binary.BigEndian.Uint32(block[pos : pos+4])), true
	}
	// Every length is checked against the block before it is added, so a
	// corrupt field can neither overflow nor slice out of range.
	pos := 4 // picture type
	mimeLen, ok := read32(pos)
	if !ok || mimeLen < 0 || mimeLen > len(block) {
		return nil, false
	}
	pos += 4 + mimeLen
	descLen, ok := read32(pos)
	if !ok || descLen < 0 || descLen > len(block) {
		return nil, false
	}
	pos += 4 + descLen + 16 // width, height, depth, colours
	dataLen, ok := read32(pos)
	if !ok || dataLen <= 0 || dataLen > len(block)-pos-4 {
		return nil, false
	}
	return block[pos+4 : pos+4+dataLen], true
}

func readMP4Picture(r io.ReaderAt, size, maxBytes int64) ([]byte, string, error) {
	ilst, ok := mp4ItemList(r, size)
	if !ok {
		return nil, "", ErrNoEmbeddedPicture
	}
	covr, ok := mp4Child(r, ilst, "covr")
	if !ok {
		return nil, "", ErrNoEmbeddedPicture
	}
	_, value, ok := mp4ItemData(r, covr, maxBytes)
	if !ok {
		return nil, "", ErrNoEmbeddedPicture
	}
	return checkedPicture(value, maxBytes)
}

func readOggPicture(path string, maxBytes int64) ([]byte, string, error) {
	raw := readOggComments(path)
	if raw == nil {
		return nil, "", ErrNoEmbeddedPicture
	}
	var picture []byte
	forEachVorbisComment(raw, func(key, value string) bool {
		upper := strings.ToUpper(strings.TrimSpace(key))
		if upper != "METADATA_BLOCK_PICTURE" && upper != "COVERART" {
			return true
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
		if err != nil {
			return true
		}
		switch upper {
		case "METADATA_BLOCK_PICTURE":
			if data, ok := parseFLACPictureBlock(decoded); ok {
				picture = data
				return false
			}
		case "COVERART":
			picture = decoded
			return false
		}
		return true
	})
	if picture == nil {
		return nil, "", ErrNoEmbeddedPicture
	}
	return checkedPicture(picture, maxBytes)
}
