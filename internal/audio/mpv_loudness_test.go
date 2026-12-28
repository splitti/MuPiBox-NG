package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real filters: a quiet and a loud recording come closer together, and nothing clips.
func TestLoudnessLevelsRecordings(t *testing.T) {
	for _, tool := range []string{"mpv", "ffmpeg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	dir := t.TempDir()
	run := func(name string, args ...string) []byte {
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
	level := func(source, filter string) (float64, float64) {
		t.Helper()
		out := filepath.Join(dir, "out.wav")
		args := []string{"--no-config", "--no-video", "--really-quiet", "--ao=pcm", "--ao-pcm-file=" + out, FloatOutput}
		if filter != "" {
			args = append(args, "--af="+filter)
		}
		run("mpv", append(args, source)...)
		raw := run("ffmpeg", "-v", "error", "-i", out, "-f", "f64le", "-")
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
	sources := map[string]string{}
	for name, volume := range map[string]float64{"quiet": 0.1, "loud": 0.9} {
		sources[name] = filepath.Join(dir, name+".wav")
		run("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=8:sample_rate=44100", "-af", fmt.Sprintf("volume=%g*8", volume), sources[name])
	}
	gap := func(mode string) float64 {
		loud, peak := level(sources["loud"], loudnessFilters[mode])
		quiet, _ := level(sources["quiet"], loudnessFilters[mode])
		if peak > 1 {
			t.Errorf("%q clips: %g", mode, peak)
		}
		return loud - quiet
	}
	plain := gap("")
	for _, mode := range []string{"soft", "strong"} {
		if got := gap(mode); got > plain/2 {
			t.Errorf("%s: %.1f dB apart, without it %.1f dB", mode, got, plain)
		}
	}
}

func TestLoudnessLiveAndForLaterTitles(t *testing.T) {
	for _, tool := range []string{"mpv", "ffmpeg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	path := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "sine=duration=20", path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	m := &MPV{NullOutput: true}
	defer m.Close()
	if m.SetLoudness("extreme") == nil {
		t.Fatal("unknown mode")
	}
	filters := func() int {
		t.Helper()
		var list []any
		if err := m.call(&list, "get_property", "af"); err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if err := m.Load(context.Background(), path, 20); err != nil {
		t.Fatal(err)
	}
	if filters() != 0 {
		t.Fatal("a filter although it is off")
	}
	for _, mode := range []string{"soft", "strong"} {
		if err := m.SetLoudness(mode); err != nil || filters() != 1 {
			t.Fatalf("%s live: %v", mode, err)
		}
	}
	if err := m.Load(context.Background(), path, 20); err != nil || filters() != 1 {
		t.Fatalf("next title: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if s, err := m.Snapshot(); err != nil || s.Ended {
		t.Fatalf("playback stopped: %+v %v", s, err)
	}
	if err := m.SetLoudness(""); err != nil || filters() != 0 {
		t.Fatalf("off again: %v", err)
	}
}
