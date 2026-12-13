package server

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// A canonical mono PCM WAV already contains the samples the mixer needs.
// Other valid WAV layouts (including extra chunks) use the existing decoder.
func readMixerWAV(ctx context.Context, path string, maxBytes, assetLimit int) ([]int16, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	var h [44]byte
	if _, err = io.ReadFull(f, h[:]); err != nil {
		return nil, false, nil
	}
	le := binary.LittleEndian
	if string(h[:4]) != "RIFF" || string(h[8:16]) != "WAVEfmt " || le.Uint32(h[16:20]) != 16 ||
		le.Uint16(h[20:22]) != 1 || le.Uint16(h[22:24]) != 1 || le.Uint32(h[24:28]) != pluginAudioSampleRate ||
		le.Uint32(h[28:32]) != 2*pluginAudioSampleRate || le.Uint16(h[32:34]) != 2 ||
		le.Uint16(h[34:36]) != 16 || string(h[36:40]) != "data" {
		return nil, false, nil
	}
	size := int64(le.Uint32(h[40:44]))
	if int64(le.Uint32(h[4:8])) != size+36 {
		return nil, false, nil
	}
	if size < 96 || size%2 != 0 || size > int64(maxBytes) || size+44 > int64(assetLimit) {
		return nil, true, errors.New("PCM WAV outside mixer limits")
	}
	info, err := f.Stat()
	if err != nil {
		return nil, true, err
	}
	if info.Size() != size+44 {
		return nil, false, nil
	}
	pcm := make([]int16, size/2)
	var block [8192]byte
	for pos := 0; pos < len(pcm); {
		if err := ctx.Err(); err != nil {
			return nil, true, err
		}
		count := min(len(block)/2, len(pcm)-pos)
		if _, err := io.ReadFull(f, block[:count*2]); err != nil {
			return nil, true, err
		}
		for i := 0; i < count; i++ {
			pcm[pos+i] = int16(le.Uint16(block[i*2:]))
		}
		pos += count
	}
	return pcm, true, nil
}
