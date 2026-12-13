package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func piperTailFixture(t *testing.T, spokenMs, silentMs int) string {
	t.Helper()
	const rate = 16000
	const headerSize = 44
	frames := (spokenMs + silentMs) * rate / 1000
	pcm := make([]byte, headerSize+frames*2)
	copy(pcm[:4], "RIFF")
	binary.LittleEndian.PutUint32(pcm[4:], uint32(len(pcm)-8))
	copy(pcm[8:12], "WAVE")
	copy(pcm[12:16], "fmt ")
	binary.LittleEndian.PutUint32(pcm[16:], 16)
	binary.LittleEndian.PutUint16(pcm[20:], 1) // PCM
	binary.LittleEndian.PutUint16(pcm[22:], 1) // mono
	binary.LittleEndian.PutUint32(pcm[24:], rate)
	binary.LittleEndian.PutUint32(pcm[28:], rate*2)
	binary.LittleEndian.PutUint16(pcm[32:], 2)
	binary.LittleEndian.PutUint16(pcm[34:], 16)
	copy(pcm[36:40], "data")
	binary.LittleEndian.PutUint32(pcm[40:], uint32(frames*2))
	for i := 0; i < spokenMs*rate/1000; i++ {
		value := int16(1200)
		if i%2 == 0 {
			value = -value
		}
		binary.LittleEndian.PutUint16(pcm[headerSize+i*2:], uint16(value))
	}
	path := filepath.Join(t.TempDir(), "voice.wav")
	if err := os.WriteFile(path, pcm, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPluginSpeechSkipsOnlyAudiblySilentWAVTail(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		spokenMs, silentMs     int
		minSeconds, maxSeconds float64
	}{
		{"long silence capped", 900, 700, .33, .35},
		{"moderate silence", 800, 300, .18, .25},
		{"short silence kept", 1000, 100, 0, 0},
		{"no silence", 1100, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := piperTailFixture(t, tc.spokenMs, tc.silentMs)
			got := pluginTTSTrailingSilenceSeconds(path)
			if got < tc.minSeconds || got > tc.maxSeconds {
				t.Fatalf("tail skip = %.3f, want [%.3f, %.3f]", got, tc.minSeconds, tc.maxSeconds)
			}
		})
	}
	invalid := filepath.Join(t.TempDir(), "broken.wav")
	if err := os.WriteFile(invalid, []byte("fake wav"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := pluginTTSTrailingSilenceSeconds(invalid); got != 0 {
		t.Fatalf("invalid WAV must not trim: %f", got)
	}
}
