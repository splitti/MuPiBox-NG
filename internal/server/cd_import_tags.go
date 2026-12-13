package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type cdImportTags struct {
	Album       string              `json:"album"`
	AlbumArtist string              `json:"albumArtist"`
	Year        string              `json:"year"`
	Genre       string              `json:"genre"`
	DiscNumber  int                 `json:"discNumber"`
	Tracks      []cdImportTrackTags `json:"tracks"`
}
type cdImportTrackTags struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

func validateCDImportTags(tags cdImportTags, count int) error {
	valid := func(s string) bool {
		return utf8.ValidString(s) && len(s) <= 512 && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	if len(tags.Tracks) != count || count < 1 || count > 99 || tags.DiscNumber < 1 || tags.DiscNumber > 99 || !valid(tags.Album) || !valid(tags.AlbumArtist) || !valid(tags.Genre) {
		return errors.New("invalid CD metadata")
	}
	if tags.Year != "" {
		y, e := strconv.Atoi(tags.Year)
		if e != nil || len(tags.Year) != 4 || y < 1000 || y > 9999 {
			return errors.New("invalid CD year")
		}
	}
	for _, t := range tags.Tracks {
		if !valid(t.Title) || !valid(t.Artist) {
			return errors.New("invalid CD track metadata")
		}
	}
	return nil
}
func defaultCDImportTags(count int) cdImportTags {
	t := cdImportTags{DiscNumber: 1, Tracks: make([]cdImportTrackTags, count)}
	for i := range t.Tracks {
		t.Tracks[i].Title = fmt.Sprintf("Track %02d", i+1)
	}
	return t
}
func cdImportSafeName(s string) string {
	var out strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if out.Len() > 85 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			out.WriteRune(r)
		} else {
			out.WriteByte('_')
		}
	}
	return strings.Trim(out.String(), " ._")
}

// ID3v2.4 UTF-8 frames, embedded in a standard RIFF id3 chunk. The PCM
// audio is not converted or copied. All tags are bounded before writing.
func cdID3Size(n int) []byte {
	return []byte{byte(n>>21) & 127, byte(n>>14) & 127, byte(n>>7) & 127, byte(n) & 127}
}
func cdID3Tag(tags cdImportTags, index int) []byte {
	var frames bytes.Buffer
	add := func(id, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		frames.WriteString(id)
		frames.Write(cdID3Size(len(value) + 1))
		frames.Write([]byte{0, 0, 3})
		frames.WriteString(value)
	}
	track := tags.Tracks[index]
	add("TIT2", track.Title)
	add("TPE1", firstText(track.Artist, tags.AlbumArtist))
	add("TPE2", tags.AlbumArtist)
	add("TALB", tags.Album)
	add("TCON", tags.Genre)
	add("TDRC", tags.Year)
	add("TRCK", fmt.Sprintf("%d/%d", index+1, len(tags.Tracks)))
	add("TPOS", strconv.Itoa(tags.DiscNumber))
	out := bytes.NewBuffer([]byte{'I', 'D', '3', 4, 0, 0})
	out.Write(cdID3Size(frames.Len()))
	out.Write(frames.Bytes())
	return out.Bytes()
}

// Verify the exact PCM payload before appending tags. No unbounded reads.
func tagCDWAV(f *os.File, expected int64, tags cdImportTags, index int) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	var riff [12]byte
	if _, err = f.ReadAt(riff[:], 0); err != nil || string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" || int64(binary.LittleEndian.Uint32(riff[4:8]))+8 != size {
		return errors.New("invalid WAV header")
	}
	var fmtOK, dataOK bool
	for pos, blocks := int64(12), 0; pos < size; blocks++ {
		if blocks >= 64 || pos+8 > size {
			return errors.New("invalid WAV chunks")
		}
		var h [8]byte
		if _, err = f.ReadAt(h[:], pos); err != nil {
			return err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		next := pos + 8 + n + (n & 1)
		if next > size {
			return errors.New("truncated WAV chunk")
		}
		switch string(h[:4]) {
		case "fmt ":
			var pcm [16]byte
			if n < 16 || fmtOK {
				return errors.New("invalid PCM format")
			}
			if _, err = f.ReadAt(pcm[:], pos+8); err != nil {
				return err
			}
			fmtOK = binary.LittleEndian.Uint16(pcm[:2]) == 1 && binary.LittleEndian.Uint16(pcm[2:4]) == 2 && binary.LittleEndian.Uint32(pcm[4:8]) == 44100 && binary.LittleEndian.Uint16(pcm[12:14]) == 4 && binary.LittleEndian.Uint16(pcm[14:]) == 16
			if !fmtOK {
				return errors.New("unexpected PCM format")
			}
		case "data":
			if dataOK || n != expected {
				return errors.New("incomplete PCM track")
			}
			dataOK = true
		case "id3 ", "ID3 ":
			return errors.New("unexpected existing WAV tags")
		}
		pos = next
	}
	if !fmtOK || !dataOK {
		return errors.New("missing PCM audio")
	}
	id3 := cdID3Tag(tags, index)
	var chunk bytes.Buffer
	chunk.WriteString("id3 ")
	_ = binary.Write(&chunk, binary.LittleEndian, uint32(len(id3)))
	chunk.Write(id3)
	if len(id3)&1 != 0 {
		chunk.WriteByte(0)
	}
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err = f.Write(chunk.Bytes()); err != nil {
		return err
	}
	var length [4]byte
	binary.LittleEndian.PutUint32(length[:], uint32(size+int64(chunk.Len())-8))
	if _, err = f.WriteAt(length[:], 4); err != nil {
		return err
	}
	return f.Sync()
}
