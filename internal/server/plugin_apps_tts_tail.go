package server

import (
	"encoding/binary"
	"io"
	"os"
)

// pluginTTSTrailingSilenceSeconds detects the quiet end of a PCM16 Piper WAV.
// It never modifies the shared cached voice file. At most 350 ms of silence
// may be skipped, leaving at least 80 ms after the last audible sample.
// Unknown formats or malformed files use the existing full-duration behavior.
func pluginTTSTrailingSilenceSeconds(path string) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.Size() < 44 || stat.Size() > 20<<20 {
		return 0
	}
	var riff [12]byte
	if _, err = io.ReadFull(f, riff[:]); err != nil ||
		string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return 0
	}

	var rate, channels, bits, format uint32
	var dataAt, dataSize int64
	var hdr [8]byte
	for off := int64(12); off+8 <= stat.Size(); {
		if _, err := f.ReadAt(hdr[:], off); err != nil {
			return 0
		}
		length := int64(binary.LittleEndian.Uint32(hdr[4:]))
		start := off + 8
		if length < 0 || start+length > stat.Size() {
			return 0
		}
		switch string(hdr[:4]) {
		case "fmt ":
			if length < 16 {
				return 0
			}
			var fmtChunk [16]byte
			if _, err := f.ReadAt(fmtChunk[:], start); err != nil {
				return 0
			}
			format = uint32(binary.LittleEndian.Uint16(fmtChunk[0:]))
			channels = uint32(binary.LittleEndian.Uint16(fmtChunk[2:]))
			rate = binary.LittleEndian.Uint32(fmtChunk[4:])
			bits = uint32(binary.LittleEndian.Uint16(fmtChunk[14:]))
		case "data":
			dataAt, dataSize = start, length
		}
		off = start + length + length%2
	}

	if format != 1 || bits != 16 || (channels != 1 && channels != 2) ||
		rate < 8000 || rate > 96000 || dataSize == 0 {
		return 0
	}
	frameBytes := int64(channels * 2)
	frames := dataSize / frameBytes
	if frames < int64(rate)/3 {
		return 0
	}
	// Read no more than the last second: small and cheap even for long books.
	lastFrames := int64(rate)
	if frames < lastFrames {
		lastFrames = frames
	}
	tail := make([]byte, lastFrames*frameBytes)
	if _, err = f.ReadAt(tail, dataAt+(frames-lastFrames)*frameBytes); err != nil {
		return 0
	}
	// A 20 ms RMS window below about -46 dBFS is treated as silence.
	// The low threshold and 80 ms retained tail avoid clipped consonants.
	windowFrames := int64(rate / 50)
	if windowFrames < 1 {
		return 0
	}
	lastVoicedEnd := int64(0)
	for end := lastFrames; end > 0; {
		start := end - windowFrames
		if start < 0 {
			start = 0
		}
		var squareSum, count int64
		for at := start * frameBytes; at+1 < end*frameBytes; at += 2 {
			s := int64(int16(binary.LittleEndian.Uint16(tail[at:])))
			squareSum += s * s
			count++
		}
		if count > 0 && squareSum >= (164*164)*count {
			lastVoicedEnd = end
			break
		}
		end = start
	}
	quiet := float64(lastFrames-lastVoicedEnd) / float64(rate)
	if quiet < 0.18 {
		return 0
	}
	skip := quiet - 0.08
	if skip > 0.35 {
		skip = 0.35
	}
	return skip
}
