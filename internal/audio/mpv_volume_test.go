package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Quiet volumes must be audible and even for every source format. The output
// is a file, so the loud steps reach no speaker.
func TestMPVVolumeIsEvenForAllSourceFormats(t *testing.T) {
	for _, tool := range []string{"mpv", "ffmpeg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	dir := t.TempDir()
	run := func(t *testing.T, name string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(name, args...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v: %s", name, err, stderr.String())
		}
		return out
	}
	// level returns the RMS level in dBFS and the highest sample.
	level := func(t *testing.T, path string) (float64, float64) {
		t.Helper()
		raw := run(t, "ffmpeg", "-v", "error", "-i", path, "-f", "f64le", "-")
		var sum, peak float64
		n := len(raw) / 8
		if n < 1000 {
			t.Fatalf("only %d samples", n)
		}
		for i := range n {
			v := math.Float64frombits(binary.LittleEndian.Uint64(raw[i*8:]))
			sum, peak = sum+v*v, max(peak, math.Abs(v))
		}
		return 10 * math.Log10(sum/float64(n)), peak
	}
	for _, source := range []struct{ name, ext, codec, format string }{
		{"WAV 16 bit", "wav", "pcm_s16le", "s16"}, {"WAV 24 bit", "wav", "pcm_s24le", "s32"}, {"FLAC 16 bit", "flac", "flac", "s16"}, {"MP3", "mp3", "libmp3lame", "s16p"},
	} {
		t.Run(source.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(source.name, " ", "-")+"."+source.ext)
			run(t, "ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.5:sample_rate=48000", "-af", "volume=0.4", "-c:a", source.codec, "-sample_fmt", source.format, path)
			out := filepath.Join(dir, "out.wav")
			render := func(volume int) (float64, float64) {
				run(t, "mpv", "--no-config", "--no-video", "--really-quiet", "--ao=pcm", "--ao-pcm-file="+out, fmt.Sprintf("--volume=%d", volume), FloatOutput, path)
				return level(t, out)
			}
			if _, peak := render(0); peak != 0 {
				t.Fatalf("volume 0 is not silent, peak %g", peak)
			}
			full, peak := render(100)
			if peak > 1 {
				t.Fatalf("clipped at volume 100, peak %g", peak)
			}
			for _, volume := range []int{1, 5, 10, 12, 13, 20} {
				got, _ := render(volume)
				// mpv's volume curve is cubic.
				if want := full + 60*math.Log10(float64(volume)/100); math.Abs(got-want) > 0.3 {
					t.Errorf("volume %d: %.1f dBFS, want %.1f", volume, got, want)
				}
			}
		})
	}
}

// The option must reach the real playback process.
func TestMPVPlaybackUsesFloatOutput(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	path := filepath.Join(t.TempDir(), "tone.wav")
	header := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	data := append(header, make([]byte, 8000*2*2)...)
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	binary.LittleEndian.PutUint32(data[40:], uint32(len(data)-44))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &MPV{NullOutput: true}
	defer m.Close()
	if err := m.Load(context.Background(), path, 12); err != nil {
		t.Fatal(err)
	}
	var format string
	if err := m.call(&format, "get_property", "audio-out-params/format"); err != nil {
		t.Fatal(err)
	}
	if format != "float" {
		t.Fatalf("mpv plays a 16-bit file as %q", format)
	}
}
