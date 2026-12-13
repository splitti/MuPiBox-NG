package tts

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

// workerScript is piper_worker.py, embedded at build time so a normal
// install never needs to ship/track it as a separate file alongside the
// mupibox binary -- see that file's own doc comment for the stdin/stdout
// protocol it implements.
//
//go:embed piper_worker.py
var workerScript []byte

// WarmPiperEngine renders text with a persistent Piper subprocess that
// loads the voice model once and keeps it resident across renders,
// instead of PiperEngine's one-process-per-job approach.
//
// Real-hardware instrumentation (Phase 11 hardware acceptance round 2,
// measured on mupibox-test) found model loading alone took ~5.6s on
// Pi-class hardware -- the dominant share of the ~8.6s observed for a
// single interactive render end-to-end -- against ~1s for the actual
// synthesis once a model is already loaded, and ~0.56s for Python
// interpreter startup/import. Keeping one loaded model resident across
// requests removes that ~5.6s from every render after the worker's
// first (which still pays it once, at startup or voice-switch time).
//
// Concurrency: Manager's single worker goroutine does not actually
// guarantee Synthesize is never called concurrently with itself -- the
// admin "preview voice" action (RenderTestClip) calls it directly from an
// HTTP-handler goroutine against this same engine instance (TTS-RACE
// analysis round). workerMu is the sole thing serializing all of that: it
// guards every access to the current worker's lifecycle (lazy start,
// restart on voice change, Close from Manager.Stop, crash-recovery
// restart). See warmWorker below for how the response-reading goroutine
// that lives *inside* one Synthesize call is kept from outliving it.
type WarmPiperEngine struct {
	pythonBin string
	limiter   CPULimiter
	log       *slog.Logger
	version   string

	scriptPath string // embedded piper_worker.py, written out once

	workerMu   sync.Mutex
	worker     *warmWorker // nil when no worker is running
	modelPath  string
	configPath string
	cpuPercent int
}

// warmWorker owns one running Piper worker subprocess's I/O for its entire
// lifetime: the process, its stdin/stdout pipes and its stderr capture
// buffer. Every field is set once at construction and never reassigned --
// the engine replaces the whole *warmWorker when it needs a different one,
// instead of mutating a shared struct's fields out from under a goroutine
// that might still be reading them (TTS-RACE A/B's root cause). All access
// still happens only while WarmPiperEngine.workerMu is held, except
// wait()/shutdown() themselves, which are safe to call from the
// response-reading goroutine without that lock (see readLine).
type warmWorker struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *bytes.Buffer // written by os/exec's own internal copy-goroutine

	waitOnce sync.Once
	waitErr  error
}

// wait reaps the subprocess, calling the real cmd.Wait() exactly once no
// matter how many goroutines call wait (sync.Once: the loser(s) of the race
// block until the winner's call returns, then all get the same result) --
// os/exec panics if Wait is called more than once on the same *exec.Cmd, so
// this is the single owner TTS-RACE's analysis round found missing.
//
// cmd.Wait() only returns once the process has exited *and* (per os/exec's
// own documented behavior) every internal copy-goroutine it started for a
// non-*os.File Stdin/Stdout/Stderr has finished -- stderr here is exactly
// that case (a *bytes.Buffer, not a pipe we opened ourselves), which is
// what makes shutdown() the correct, sufficient fix for TTS-RACE A: no
// stderr read may happen before wait() has returned.
func (w *warmWorker) wait() error {
	w.waitOnce.Do(func() { w.waitErr = w.cmd.Wait() })
	return w.waitErr
}

// shutdown stops the worker and blocks until it is fully reaped. Closing
// stdin is the worker's designed clean-shutdown signal (its stdin-read loop
// ends on EOF and exits 0, see piper_worker.py) -- preferred over killing it
// outright so an in-progress render (if any) has a chance to finish writing
// its output file. If it does not exit on its own within 5s, it is killed.
// Either way wait() is always called, so by the time shutdown returns the
// process is gone, its stdout pipe is closed (unblocking any goroutine
// still reading it) and its stderr buffer is final. Idempotent and safe to
// call more than once (e.g. once from inside readLine on a timeout, again
// from the caller's subsequent cleanup) and safe to call from any
// goroutine, without workerMu.
func (w *warmWorker) shutdown() {
	_ = w.stdin.Close()
	done := make(chan struct{})
	go func() { w.wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		if w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
		<-done
	}
}

// readLine reads one newline-delimited response from the worker's stdout,
// racing the blocking read against ctx so a stuck worker cannot hang the
// caller forever. Unlike the pre-fix version, a ctx win does not just
// return early: it actively shuts the worker down (guaranteed to unblock
// the pipe read, see shutdown) and joins the reading goroutine before
// returning, so no goroutine is ever left running past this function's
// return, and nothing still touches w.stdout/w.stderr afterwards -- the
// direct fix for TTS-RACE B. The read happens against a local reference to
// w.stdout, captured once; the goroutine never dereferences any mutable
// engine field.
func (w *warmWorker) readLine(ctx context.Context) ([]byte, error) {
	stdout := w.stdout
	type result struct {
		line []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := stdout.ReadBytes('\n')
		ch <- result{line, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return bytes.TrimSpace(r.line), nil
	case <-ctx.Done():
		w.shutdown()
		<-ch // join: guaranteed to arrive promptly now the pipe is closed/process dead
		return nil, ctx.Err()
	}
}

// NewWarmPiperEngine writes the embedded worker script to cacheDir (once;
// idempotent, safe to call again on restart) and returns an engine that
// starts the actual Python worker subprocess lazily, on first Synthesize
// call, so a box with TTS configured but never used yet does not pay the
// model-load cost at startup.
func NewWarmPiperEngine(pythonBin string, limiter CPULimiter, cacheDir string, log *slog.Logger) (*WarmPiperEngine, error) {
	if strings.TrimSpace(pythonBin) == "" {
		pythonBin = "python3"
	}
	if limiter == nil {
		limiter = NewNicePriorityLimiter(log)
	}
	if log == nil {
		log = slog.Default()
	}
	version, err := detectPiperVersion(pythonBin)
	if err != nil {
		return nil, fmt.Errorf("detect piper-tts version: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0750); err != nil {
		return nil, fmt.Errorf("create tts cache directory: %w", err)
	}
	scriptPath := filepath.Join(cacheDir, "piper_worker.py")
	// 0640: readable only by the service user/group, matching the rest of
	// the TTS cache directory's permissions -- this is generated code that
	// runs as a subprocess, not user data, but there is no reason to make
	// it world-readable either.
	if err := os.WriteFile(scriptPath, workerScript, 0640); err != nil {
		return nil, fmt.Errorf("write embedded piper worker script: %w", err)
	}
	return &WarmPiperEngine{
		pythonBin: pythonBin, limiter: limiter, log: log, version: version,
		scriptPath: scriptPath,
	}, nil
}

func (p *WarmPiperEngine) Name() string    { return "piper" }
func (p *WarmPiperEngine) Version() string { return p.version }

type workerRequest struct {
	Text       string `json:"text"`
	OutputPath string `json:"output_path"`
	SpeakerID  *int   `json:"speaker_id,omitempty"`
}

type workerResponse struct {
	Ready bool   `json:"ready,omitempty"`
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

// Synthesize implements Engine. It starts (or restarts, if voice.ModelPath
// changed since the last call -- e.g. after SwitchLanguage) the persistent
// worker, then sends one request line and waits for one response line.
func (p *WarmPiperEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, backgroundCPUPercent int) error {
	if _, err := os.Stat(voice.ModelPath); err != nil {
		return fmt.Errorf("voice model %s is missing or unreadable: %w", voice.ModelPath, err)
	}
	p.workerMu.Lock()
	defer p.workerMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := p.ensureWorkerLocked(ctx, voice, backgroundCPUPercent); err != nil {
		return err
	}
	w := p.worker

	req := workerRequest{Text: text, OutputPath: outPath, SpeakerID: voice.SpeakerID}
	line, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode piper worker request: %w", err)
	}
	if _, err := w.stdin.Write(append(line, '\n')); err != nil {
		// The worker died between requests (crashed, killed, or its
		// stdin pipe broke) -- drop it so the NEXT Synthesize call
		// respawns from scratch instead of repeating the same write
		// failure forever. This request itself still fails; the caller
		// (Manager.processOneJob) already treats a failed job as a
		// normal retryable failure, not a fatal one.
		p.closeWorkerLocked()
		return fmt.Errorf("write to piper worker (worker died, will respawn on next request): %w", err)
	}

	respLine, err := w.readLine(ctx)
	if err != nil {
		p.closeWorkerLocked()
		return fmt.Errorf("read piper worker response (worker died, will respawn on next request): %w", err)
	}
	var resp workerResponse
	if err := json.Unmarshal(respLine, &resp); err != nil {
		p.closeWorkerLocked()
		return fmt.Errorf("decode piper worker response: %w (raw: %s)", err, string(respLine))
	}
	if !resp.OK {
		return fmt.Errorf("piper worker render failed: %s", resp.Error)
	}
	return nil
}

// ensureWorkerLocked starts the worker if none is running, or restarts it
// if the requested voice's model/config path differs from the currently
// loaded one (a language/voice change). Caller must hold workerMu.
func (p *WarmPiperEngine) ensureWorkerLocked(ctx context.Context, voice store.TTSVoice, backgroundCPUPercent int) error {
	if p.worker != nil && p.modelPath == voice.ModelPath && p.configPath == voice.ConfigPath {
		if p.cpuPercent == backgroundCPUPercent {
			return nil
		}
		// The warm worker survives individual renders. Update its quota on
		// priority/setting changes instead of inheriting the first job's cap.
		if err := p.limiter.Prepare(p.worker.cmd.Process.Pid, backgroundCPUPercent); err == nil {
			p.cpuPercent = backgroundCPUPercent
			return nil
		} else {
			p.log.Warn("tts cpu limit update failed; restarting warm worker", "error", err)
		}
	}
	p.closeWorkerLocked() // no-op if nothing was running; otherwise fully reaps the old one first

	args := []string{p.scriptPath, "--model", voice.ModelPath}
	if strings.TrimSpace(voice.ConfigPath) != "" {
		args = append(args, "--config", voice.ConfigPath)
	}
	cmd := exec.Command(p.pythonBin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("open piper worker stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("open piper worker stdout: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start piper worker: %w", err)
	}
	if cmd.Process != nil {
		if err := p.limiter.Prepare(cmd.Process.Pid, backgroundCPUPercent); err != nil {
			p.log.Warn("tts cpu limiting failed for warm worker, falling back to low process priority", "error", err)
			if fallbackErr := NewNicePriorityLimiter(p.log).Prepare(cmd.Process.Pid, backgroundCPUPercent); fallbackErr != nil {
				p.log.Warn("tts process-priority fallback also failed", "error", fallbackErr)
			}
		}
	}
	w := &warmWorker{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout), stderr: &stderr}

	// Cap model loading independently, but never outlive the requesting
	// context: a background job can be preempted even during warm-up.
	readyCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	readyLine, err := w.readLine(readyCtx)
	if err != nil {
		// w.readLine already shut the worker down on a readyCtx timeout;
		// calling shutdown again here is a cheap no-op in that case, and
		// the *required* call in every other failure case (pipe closed
		// because the process crashed on its own) -- either way, by the
		// time shutdown returns, cmd.Wait() has returned, which per
		// os/exec's own documented behavior means its internal stderr
		// copy-goroutine has also finished, so stderr.String() below can
		// no longer race a concurrent write (TTS-RACE A).
		w.shutdown()
		stderrText := strings.TrimSpace(w.stderr.String())
		if stderrText != "" {
			return fmt.Errorf("piper worker failed to start: %w (stderr: %s)", err, stderrText)
		}
		return fmt.Errorf("piper worker failed to start: %w", err)
	}
	var ready workerResponse
	if err := json.Unmarshal(readyLine, &ready); err != nil {
		w.shutdown()
		return fmt.Errorf("decode piper worker ready line: %w (raw: %s)", err, string(readyLine))
	}
	if !ready.Ready {
		w.shutdown()
		return fmt.Errorf("piper worker model load failed: %s", ready.Error)
	}

	p.worker = w
	p.modelPath = voice.ModelPath
	p.configPath = voice.ConfigPath
	p.cpuPercent = backgroundCPUPercent
	return nil
}

// closeWorkerLocked stops the current worker, if any, and clears the
// engine's bookkeeping so the next Synthesize call starts a fresh one.
// Caller must hold workerMu. Safe to call when no worker is running.
func (p *WarmPiperEngine) closeWorkerLocked() {
	if p.worker == nil {
		return
	}
	p.worker.shutdown()
	p.worker = nil
	p.modelPath = ""
	p.configPath = ""
	p.cpuPercent = 0
}

// Close stops the worker subprocess, if running. Called from
// Manager.Stop() (via the engineCloser interface check there) as part of
// graceful shutdown, so a restart/deploy never leaves an orphan Piper
// worker process behind.
func (p *WarmPiperEngine) Close() error {
	p.workerMu.Lock()
	defer p.workerMu.Unlock()
	p.closeWorkerLocked()
	return nil
}
