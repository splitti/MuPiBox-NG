package tts

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TTS-RACE (pre-existing, found during HW-001's regression sweep, unrelated
// to PROV-001/SRV-001/HW-001): deterministic reproduction of two distinct
// data races that used to exist in WarmPiperEngine.ensureWorkerLocked's
// worker-start failure path, now fixed by giving the response-reading
// goroutine an explicit, joined lifecycle (warmWorker.readLine/shutdown in
// piper_warm.go). These tests must stay race-free under `go test -race`;
// they are the regression guard for that fix.
//
// Root cause (fixed): readResponseLineWithContext used to spawn an
// unsynchronized goroutine and race it against ctx.Done() in a select. On
// ctx.Done() it returned immediately while that goroutine was left running
// ("leaked" -- the old code comment already acknowledged the leak, but
// treated it as a bounded resource leak only, not also a data race): never
// joined, never synchronized against, while the caller (still holding
// workerMu) went on to read/overwrite state that goroutine could still be
// touching.
//
// Both tests below are deterministic by construction, not by sleeping and
// hoping: race A forces the worker process to still be alive (and its
// stderr pipe to have more buffered data than the OS pipe can hold in one
// go) at the exact moment ensureWorkerLocked would read the stderr buffer,
// so os/exec's internal stderr-copy goroutine is *structurally guaranteed*
// to still be writing to it if nothing joins cmd.Wait() first. Race B
// starts from an already-cancelled context so the select resolves via
// ctx.Done() before the newly spawned reader goroutine has had any
// opportunity to run (ordinary goroutine scheduling, not a timing gamble: a
// freshly spawned goroutine is never preempted into immediately by the
// spawning one), then exercises the exact sequence a worker restart
// performs afterwards.

// writeStartupCrashWorker is a *sh* stand-in for piper_worker.py (like
// writeFakeWarmPython in piper_warm_test.go) that writes ~300KB to stderr
// -- comfortably over the ~64KB default Linux pipe buffer, so os/exec's
// internal stderr-copy goroutine necessarily still has buffered data left
// to drain after the process has already exited and our side has observed
// stdout EOF -- and then exits without ever writing a "ready" line.
func writeStartupCrashWorker(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-python3-crash")
	script := `#!/bin/sh
if [ "$1" = "-c" ]; then echo "1.8.0"; exit 0; fi
i=0
while [ $i -lt 3000 ]; do
  echo "synthetic worker stderr noise line $i 0123456789012345678901234567890123456789012345678901234567890123456789" >&2
  i=$((i+1))
done
exit 7
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestWarmPiperEngine_StderrReadRacesStartupFailure is Race A's regression
// guard. Before the fix this failed under `go test -race` with:
// "Read at [...] bytes.(*Buffer).String() [...] ensureWorkerLocked [...]
// / Previous write [...] bytes.(*Buffer).ReadFrom()" (os/exec's internal
// stderr copy-goroutine). Reachable any time the worker fails to start
// while emitting a non-trivial amount of stderr (crash, OOM-kill, bad model
// file, Python/onnxruntime import error) -- a realistic Pi-class-hardware
// event, not a test-only construction. Deliberately keeps the >64KB stderr
// burst (not shrunk to "make the race go away") so this still proves
// stderr.String() only ever runs after the writer side is fully done,
// regardless of how much was written.
func TestWarmPiperEngine_StderrReadRacesStartupFailure(t *testing.T) {
	bin := writeStartupCrashWorker(t)
	engine, err := NewWarmPiperEngine(bin, &recordingLimiter{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	voice := fakeVoice(t, "v1")
	out := filepath.Join(t.TempDir(), "out.wav")
	err = engine.Synthesize(context.Background(), voice, "hi", out, 30)
	if err == nil {
		t.Fatal("expected the crashing worker start to report an error")
	}
	if !strings.Contains(err.Error(), "synthetic worker stderr noise") {
		t.Fatalf("expected the full crash stderr to be reported, got: %v", err)
	}
}

// TestWarmPiperEngine_LeakedReaderRacesFieldReassignment is Race B's
// regression guard, exercised directly against warmWorker (the type the
// fix introduced) rather than through a full Synthesize call, to isolate
// exactly the mechanism that used to race: a real (but trivial, "cat"-like)
// subprocess whose stdout never produces a line, read via readLine with an
// already-cancelled context, followed immediately by constructing a second
// warmWorker the way ensureWorkerLocked's restart path does. Before the fix
// this failed under `go test -race` with a Read/Write conflict on the
// engine's stdout field (and, in a second, related report, on a
// GC-recycled bufio.Reader object at the same address).
func TestWarmPiperEngine_LeakedReaderRacesFieldReassignment(t *testing.T) {
	w1 := startBlockingReaderWorker(t)
	defer w1.shutdown()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled before the call

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = w1.readLine(ctx)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("readLine did not return after ctx was cancelled -- join is broken")
	}

	// What ensureWorkerLocked's restart path does immediately afterwards:
	// construct and use a completely separate worker. Before the fix, the
	// first worker's leaked reader goroutine could still be touching shared
	// engine state at this point.
	w2 := startBlockingReaderWorker(t)
	defer w2.shutdown()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel2()
	if _, err := w2.readLine(ctx2); err == nil {
		t.Fatal("expected the second worker's read to time out too (it never writes anything)")
	}
}

// TestWarmPiperEngine_ReadLineJoinsReaderBeforeReturning is the explicit
// "no leaked reader" proof requested for this round: it does not merely
// rely on the absence of a race report, it proves the underlying OS
// process is actually gone (not just that our Go-level bookkeeping says
// so) immediately after readLine returns from a cancelled context -- the
// concrete, process-level meaning of "the reader is done and the worker is
// cleaned up" here, without using runtime.NumGoroutine().
func TestWarmPiperEngine_ReadLineJoinsReaderBeforeReturning(t *testing.T) {
	w := startBlockingReaderWorker(t)
	pid := w.cmd.Process.Pid

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.readLine(ctx); err == nil {
		t.Fatal("expected readLine to report an error for the cancelled context")
	}

	proc, err := os.FindProcess(pid)
	if err == nil && proc.Signal(nil) == nil {
		t.Fatalf("worker process pid %d is still alive after readLine returned -- shutdown/join did not complete", pid)
	}
}

// startBlockingReaderWorker starts a real, trivial subprocess ("cat": reads
// stdin until EOF, writes nothing to stdout ever) wrapped as a *warmWorker,
// for tests that need readLine()/shutdown() to drive an actual process
// lifecycle without pulling in the full Piper worker protocol.
func startBlockingReaderWorker(t *testing.T) *warmWorker {
	t.Helper()
	cmd := exec.Command("cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return &warmWorker{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout), stderr: &stderr}
}
