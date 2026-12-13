package tts

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

// writeFakeWarmPython installs a shell-script stand-in for both the
// version-probe invocation (`-c ...`) NewWarmPiperEngine makes and the
// persistent-worker invocation WarmPiperEngine.Synthesize makes
// (`<scriptPath> --model ... --config ...`), implementing the
// piper_worker.py stdin/stdout JSON-line protocol directly in shell so
// these tests exercise the Go-side warm-worker lifecycle (start once,
// reuse, restart on voice change, crash recovery, clean Close) without
// needing piper-tts actually installed. startCounterFile is incremented
// once per worker process start, letting tests assert how many times the
// (expensive, in real Piper, ~5.6s) "model load" actually happened.
func writeFakeWarmPython(t *testing.T, startCounterFile string, crashOnRequestN int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-python3")
	script := `#!/bin/sh
if [ "$1" = "-c" ]; then echo "1.8.0"; exit 0; fi
# Worker mode: $1 is the (ignored -- this fake IS the worker) script path.
echo "worker start" >> "` + startCounterFile + `"
echo '{"ready": true}'
n=0
while IFS= read -r line; do
  n=$((n+1))
  if [ "$n" = "` + strconv.Itoa(crashOnRequestN) + `" ]; then
    exit 1
  fi
  out=$(echo "$line" | sed -n 's/.*"output_path":"\([^"]*\)".*/\1/p')
  echo "rendered" > "$out"
  echo '{"ok": true}'
done
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeVoice(t *testing.T, id string) store.TTSVoice {
	t.Helper()
	modelPath := filepath.Join(t.TempDir(), id+".onnx")
	if err := os.WriteFile(modelPath, []byte("model"), 0600); err != nil {
		t.Fatal(err)
	}
	return store.TTSVoice{ID: id, ModelPath: modelPath, ConfigPath: modelPath + ".json"}
}

// TestWarmPiperEngineReusesWorkerAcrossRenders is the core justification
// for this engine existing at all: the (expensive) worker start/model-load
// must happen once, not once per render.
func TestWarmPiperEngineReusesWorkerAcrossRenders(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "starts.log")
	bin := writeFakeWarmPython(t, counter, 0)
	engine, err := NewWarmPiperEngine(bin, &recordingLimiter{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	voice := fakeVoice(t, "v1")
	for i := 0; i < 5; i++ {
		out := filepath.Join(t.TempDir(), "out.wav")
		if err := engine.Synthesize(context.Background(), voice, "Hallo", out, 30); err != nil {
			t.Fatalf("render %d: %v", i, err)
		}
		if content, _ := os.ReadFile(out); string(content) != "rendered\n" {
			t.Fatalf("render %d: unexpected output %q", i, content)
		}
	}
	starts, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(starts), "worker start"); got != 1 {
		t.Fatalf("expected exactly 1 worker start across 5 renders, got %d", got)
	}
}

// TestWarmPiperEngineRestartsOnVoiceChange covers SwitchLanguage's effect:
// a different model/config path must load a fresh worker, not silently
// keep speaking with the old (now-wrong) voice.
func TestWarmPiperEngineRestartsOnVoiceChange(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "starts.log")
	bin := writeFakeWarmPython(t, counter, 0)
	engine, err := NewWarmPiperEngine(bin, &recordingLimiter{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	voiceA := fakeVoice(t, "a")
	voiceB := fakeVoice(t, "b")
	out := filepath.Join(t.TempDir(), "out.wav")
	if err := engine.Synthesize(context.Background(), voiceA, "x", out, 30); err != nil {
		t.Fatal(err)
	}
	if err := engine.Synthesize(context.Background(), voiceA, "y", out, 30); err != nil {
		t.Fatal(err)
	}
	if err := engine.Synthesize(context.Background(), voiceB, "z", out, 30); err != nil {
		t.Fatal(err)
	}
	starts, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(starts), "worker start"); got != 2 {
		t.Fatalf("expected 2 worker starts (voiceA once, voiceB once), got %d", got)
	}
}

// TestWarmPiperEngineRecoversAfterWorkerCrash: a request that kills the
// worker must not permanently break the engine -- the next Synthesize
// call has to respawn a fresh worker and succeed.
func TestWarmPiperEngineRecoversAfterWorkerCrash(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "starts.log")
	bin := writeFakeWarmPython(t, counter, 2) // crash on the 2nd request
	engine, err := NewWarmPiperEngine(bin, &recordingLimiter{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	voice := fakeVoice(t, "v1")
	out := filepath.Join(t.TempDir(), "out.wav")
	if err := engine.Synthesize(context.Background(), voice, "one", out, 30); err != nil {
		t.Fatalf("first render should succeed: %v", err)
	}
	if err := engine.Synthesize(context.Background(), voice, "two", out, 30); err == nil {
		t.Fatal("expected the crashing request itself to report an error")
	}
	// The engine must recover on the next call, not stay wedged.
	if err := engine.Synthesize(context.Background(), voice, "three", out, 30); err != nil {
		t.Fatalf("third render should succeed after respawn: %v", err)
	}
	starts, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(starts), "worker start"); got != 2 {
		t.Fatalf("expected 2 worker starts (initial + respawn after crash), got %d", got)
	}
}

// TestWarmPiperEngineCloseStopsWorkerCleanly verifies Close() actually
// terminates the subprocess (via stdin EOF, the worker's designed clean
// exit) rather than leaking it, and that Close is safe to call when no
// worker was ever started.
func TestWarmPiperEngineCloseStopsWorkerCleanly(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "starts.log")
	bin := writeFakeWarmPython(t, counter, 0)
	engine, err := NewWarmPiperEngine(bin, &recordingLimiter{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Close with no worker ever started: must not panic/error.
	if err := engine.Close(); err != nil {
		t.Fatalf("Close with no worker running: %v", err)
	}

	voice := fakeVoice(t, "v1")
	out := filepath.Join(t.TempDir(), "out.wav")
	if err := engine.Synthesize(context.Background(), voice, "hi", out, 30); err != nil {
		t.Fatal(err)
	}
	pid := engine.worker.cmd.Process.Pid
	if err := engine.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// The process must actually be gone, not orphaned.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if proc, err := os.FindProcess(pid); err != nil || proc.Signal(nil) != nil {
			return // process is gone, as expected
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("worker process pid %d still alive after Close", pid)
}

// TestManagerStopClosesEngineIfCloser verifies the Manager.Stop()
// integration point: an engine implementing engineCloser (WarmPiperEngine)
// gets Close()d as part of a normal Manager.Stop(), so a service
// restart/deploy never leaves an orphan Piper worker process behind.
func TestManagerStopClosesEngineIfCloser(t *testing.T) {
	closed := make(chan struct{}, 1)
	engine := &closeTrackingEngine{closed: closed}
	db := newTestStore(t)
	m := NewManager(db, engine, t.TempDir(), nil, nil)
	if err := m.Recover(); err != nil {
		t.Fatal(err)
	}
	m.Start()
	m.Stop()
	select {
	case <-closed:
	default:
		t.Fatal("expected engine.Close() to be called by Manager.Stop()")
	}
}

type closeTrackingEngine struct {
	closed chan struct{}
}

func (e *closeTrackingEngine) Name() string    { return "fake" }
func (e *closeTrackingEngine) Version() string { return "1" }
func (e *closeTrackingEngine) Synthesize(context.Context, store.TTSVoice, string, string, int) error {
	return nil
}
func (e *closeTrackingEngine) Close() error {
	select {
	case e.closed <- struct{}{}:
	default:
	}
	return nil
}
