package core

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/audio"
)

// HW-001 (Blockierung des globalen Controller-Mutex während mpv.Load()):
// GREEN regression suite for the context-cancellable-Load + generation +
// backendMu fix. gatedAudio is a test-only fake that lets a test pause
// Controller.load() mid-flight (signalling "entered", then blocking on a
// release gate or on ctx.Done(), whichever comes first) to deterministically
// exercise the responsiveness and supersession guarantees without any real
// sleeps/timeouts.
type gatedAudio struct {
	fakeAudio

	mu           sync.Mutex
	entered      chan struct{}
	release      chan struct{}
	armed        bool
	ignoreCancel bool // simulates a backend that fails to honor cancellation
	resultErr    error
	playing      bool
	pauseCalls   int
	// CONTROLLER-AUDIT-001: a second, independent gate for Seek() -- Seek
	// takes no context, so it cannot be interrupted by cancellation like
	// Load(); it simply blocks until released, letting a test hold it "in
	// flight" across a concurrent track change.
	seekArmed   bool
	seekEntered chan struct{}
	seekRelease chan struct{}
	lastPause   bool
}

func (g *gatedAudio) rearm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = true
	g.entered = make(chan struct{})
	g.release = make(chan struct{})
}

func (g *gatedAudio) disarm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = false
}

// armSeek is CONTROLLER-AUDIT-001's gate: the next Seek() call blocks after
// signalling seekEntered until the test closes seekRelease.
func (g *gatedAudio) armSeek() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seekArmed = true
	g.seekEntered = make(chan struct{})
	g.seekRelease = make(chan struct{})
}

func (g *gatedAudio) isPlaying() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.playing
}

func (g *gatedAudio) pauseCallCount() (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pauseCalls, g.lastPause
}

func (g *gatedAudio) Load(ctx context.Context, p string, v int) error {
	g.mu.Lock()
	armed, entered, release, ignoreCancel, resultErr := g.armed, g.entered, g.release, g.ignoreCancel, g.resultErr
	g.armed = false
	g.mu.Unlock()
	if armed {
		close(entered)
		if ignoreCancel {
			<-release
			if resultErr != nil {
				return resultErr
			}
		} else {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	g.mu.Lock()
	g.playing = true
	g.mu.Unlock()
	return g.fakeAudio.Load(ctx, p, v)
}

func (g *gatedAudio) Pause(v bool) error {
	g.mu.Lock()
	g.pauseCalls++
	g.lastPause = v
	g.mu.Unlock()
	return g.fakeAudio.Pause(v)
}

func (g *gatedAudio) Stop() error {
	g.mu.Lock()
	g.playing = false
	g.mu.Unlock()
	return g.fakeAudio.Stop()
}

func (g *gatedAudio) Seek(v float64) error {
	g.mu.Lock()
	armed, entered, release := g.seekArmed, g.seekEntered, g.seekRelease
	g.seekArmed = false
	g.mu.Unlock()
	if armed {
		close(entered)
		<-release
	}
	return g.fakeAudio.Seek(v)
}

func setupGated(t *testing.T) (*Controller, *gatedAudio, string) {
	t.Helper()
	c, fa, id := setup(t)
	g := &gatedAudio{fakeAudio: *fa}
	g.rearm()
	c.backend = g
	return c, g, id
}

func waitFor(t *testing.T, timeout time.Duration, label string, ch <-chan error) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatalf("%s returned an unexpected error: %v", label, err)
		}
	case <-time.After(timeout):
		t.Fatalf("%s never returned within %v", label, timeout)
	}
}

// --- Responsiveness: Status()/Stop/Pause/mu itself must not wait behind a
// blocked backend.Load() anymore (the HW-001 bug itself). ---

func TestHW001_StatusRespondsDuringLoad(t *testing.T) {
	c, g, id := setupGated(t)
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	start := time.Now()
	_ = c.Status()
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("Status() took %v while Load() was gated, want <100ms", d)
	}

	close(g.release)
	waitFor(t, time.Second, "Play", playDone)
}

func TestHW001_StatusPollingRespondsDuringLoad(t *testing.T) {
	c, g, id := setupGated(t)
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	var wg sync.WaitGroup
	results := make(chan time.Duration, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			c.Status()
			results <- time.Since(start)
		}()
	}
	wg.Wait()
	close(results)
	for d := range results {
		if d > 100*time.Millisecond {
			t.Fatalf("a Status() poll took %v while Load() was gated, want <100ms", d)
		}
	}

	close(g.release)
	waitFor(t, time.Second, "Play", playDone)
}

func TestHW001_ControllerMutexNotHeldDuringLoad(t *testing.T) {
	c, g, id := setupGated(t)
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	acquired := make(chan struct{})
	go func() {
		c.mu.Lock()
		close(acquired)
		c.mu.Unlock()
	}()
	select {
	case <-acquired:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("c.mu was not acquirable while backend.Load() was gated -- HW-001 has regressed")
	}

	close(g.release)
	waitFor(t, time.Second, "Play", playDone)
}

func TestHW001_StopDuringLoadCancelsPromptly(t *testing.T) {
	c, g, id := setupGated(t)
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	start := time.Now()
	if err := c.Execute(Command{Action: "stop"}); err != nil {
		t.Fatalf("stop returned error: %v", err)
	}
	// Stop's own backend.Stop() call waits for A's cancellation cleanup to
	// release backendMu (bounded, ms-scale here since the gate honors
	// ctx.Done()), never its old multi-second load deadline.
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("stop took %v, want well under the old ~17s load deadline", d)
	}
	if st := c.Status(); st.State != "stopped" {
		t.Fatalf("expected stopped state, got %+v", st)
	}
	if g.isPlaying() {
		t.Fatal("backend still reports playing after Stop cancelled the in-flight load")
	}

	waitFor(t, time.Second, "the superseded Play", playDone)
}

// --- Play B supersedes Play A ---

func TestHW001_PlayBDuringLoadASupersedesA(t *testing.T) {
	c, g, id := setupGated(t)
	aDone := make(chan error, 1)
	go func() { aDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	bDone := make(chan error, 1)
	go func() {
		bDone <- c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1"})
	}()

	waitFor(t, time.Second, "A", aDone)
	waitFor(t, time.Second, "B", bDone)

	st := c.Status()
	if st.State != "playing" || len(st.Queue) != 1 || st.Queue[0].Provider != "radio" {
		t.Fatalf("expected B (radio) to win, got %+v", st)
	}
	if !g.isPlaying() {
		t.Fatal("backend does not report playing after B won")
	}
}

// --- Pause during an unrelated in-flight load (Option B, §13) ---

func TestHW001_PauseDuringLoad(t *testing.T) {
	c, g, id := setupGated(t)
	g.disarm() // the initial load must run un-gated; only "next" below is gated
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.State != "playing" {
		t.Fatalf("setup: expected playing, got %+v", st)
	}

	g.rearm()
	nextDone := make(chan error, 1)
	go func() { nextDone <- c.Execute(Command{Action: "next"}) }()
	select {
	case <-g.entered:
	case <-time.After(time.Second):
		t.Fatal("next's load never entered the gate")
	}

	start := time.Now()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("pause took %v while an unrelated load was in flight, want <100ms", d)
	}

	close(g.release)
	waitFor(t, time.Second, "next", nextDone)

	if st := c.Status(); st.State != "paused" {
		t.Fatalf("expected the pending load to settle into paused, got %+v", st)
	}
	if calls, last := g.pauseCallCount(); calls != 1 || !last {
		t.Fatalf("expected exactly one backend.Pause(true) call, got calls=%d last=%v", calls, last)
	}
}

// --- Stale results must never commit Controller state (Rule 7/8) ---

func TestHW001_StaleSuccessAfterStop(t *testing.T) {
	c, g, id := setupGated(t)
	g.ignoreCancel = true // fake deliberately ignores cancellation
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	stopDone := make(chan error, 1)
	go func() { stopDone <- c.Execute(Command{Action: "stop"}) }()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-stopDone:
		t.Fatal("stop returned before the misbehaving load released backendMu")
	default:
	}

	close(g.release) // the fake now reports a late success anyway
	waitFor(t, time.Second, "the stale load", playDone)
	waitFor(t, time.Second, "stop", stopDone)

	if st := c.Status(); st.State != "stopped" {
		t.Fatalf("stale success resurrected state: %+v", st)
	}
	if g.isPlaying() {
		t.Fatal("backend still reports playing after a stale success following Stop")
	}
}

func TestHW001_StaleSuccessAfterPlayB(t *testing.T) {
	c, g, id := setupGated(t)
	g.ignoreCancel = true
	aDone := make(chan error, 1)
	go func() { aDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	bDone := make(chan error, 1)
	go func() {
		bDone <- c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1"})
	}()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-bDone:
		t.Fatal("play B returned before A released backendMu")
	default:
	}

	close(g.release) // A "ignores" cancellation, reports a stale success
	waitFor(t, time.Second, "A", aDone)
	waitFor(t, time.Second, "B", bDone)

	st := c.Status()
	if st.State != "playing" || len(st.Queue) != 1 || st.Queue[0].Provider != "radio" {
		t.Fatalf("expected B to have won intact, got %+v", st)
	}
	if !g.isPlaying() {
		t.Fatal("A's stale-success cleanup left the backend stopped after B had already started -- B must win intact (this is the TOCTOU regression test)")
	}
}

func TestHW001_StaleErrorAfterPlayB(t *testing.T) {
	c, g, id := setupGated(t)
	g.ignoreCancel = true
	g.resultErr = errors.New("real mpv failure")
	aDone := make(chan error, 1)
	go func() { aDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	bDone := make(chan error, 1)
	go func() {
		bDone <- c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1"})
	}()
	time.Sleep(20 * time.Millisecond)

	close(g.release) // A "ignores" cancellation and reports a real failure, too late to matter
	waitFor(t, time.Second, "A", aDone)
	waitFor(t, time.Second, "B", bDone)

	st := c.Status()
	if st.State != "playing" || st.Queue[0].Provider != "radio" {
		t.Fatalf("expected B to win despite A's late real error, got %+v", st)
	}
	if st.Error != "" {
		t.Fatalf("A's stale real error leaked into Controller state: %q", st.Error)
	}
}

// --- Close cancels an in-flight load instead of waiting it out ---

func TestHW001_CloseDuringLoadCancelsPromptly(t *testing.T) {
	c, g, id := setupGated(t)
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	<-g.entered

	start := time.Now()
	closeDone := make(chan error, 1)
	go func() { closeDone <- c.Close() }()
	waitFor(t, time.Second, "Close", closeDone)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("Close() took %v, want well under the old ~17s load deadline", d)
	}

	waitFor(t, time.Second, "the in-flight load", playDone)
}

// --- Korrektur 1: Execute stays synchronous; a real load error is returned
// directly to the caller, never nil-now/error-later. ---

func TestHW001_RealLoadErrorSurfacesSynchronously(t *testing.T) {
	c, b, id := setup(t)
	b.loadError = true
	err := c.Execute(Command{Action: "folder", FolderID: id})
	if err == nil {
		t.Fatal("expected Execute to return the real load error synchronously")
	}
	if st := c.Status(); st.State != "error" || st.Error == "" {
		t.Fatalf("expected the error state to already be visible when Execute returns, got %+v", st)
	}
}

// --- Plain regressions: normal paths must behave exactly as before ---

func TestHW001_NormalLoadSuccessUnaffected(t *testing.T) {
	c, b, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.State != "playing" || b.loaded != 1 {
		t.Fatalf("unexpected state after a normal load: %+v loaded=%d", st, b.loaded)
	}
}

func TestHW001_StopWithoutActiveLoadUnaffected(t *testing.T) {
	c, _, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.State != "stopped" {
		t.Fatalf("expected stopped, got %+v", st)
	}
}

// --- Backend serialization: never more than one backend method in flight,
// even under a heavy mix of concurrent commands (Volume/Pause/Stop/Load). ---

type reentryGuardBackend struct {
	audio.Simulated
	active    int32
	violated  atomic.Bool
	loadCount atomic.Int64
}

func (r *reentryGuardBackend) enter(t *testing.T, name string) func() {
	if n := atomic.AddInt32(&r.active, 1); n > 1 {
		r.violated.Store(true)
		t.Errorf("backend reentry: %s ran while %d backend calls were active", name, n)
	}
	time.Sleep(time.Millisecond)
	return func() { atomic.AddInt32(&r.active, -1) }
}
func (r *reentryGuardBackend) guardedLoad(t *testing.T, ctx context.Context, p string, v int) error {
	defer r.enter(t, "Load")()
	r.loadCount.Add(1)
	return r.Simulated.Load(ctx, p, v)
}
func (r *reentryGuardBackend) guardedPause(t *testing.T, v bool) error {
	defer r.enter(t, "Pause")()
	return r.Simulated.Pause(v)
}
func (r *reentryGuardBackend) guardedVolume(t *testing.T, v int) error {
	defer r.enter(t, "Volume")()
	return r.Simulated.Volume(v)
}
func (r *reentryGuardBackend) guardedStop(t *testing.T) error {
	defer r.enter(t, "Stop")()
	return r.Simulated.Stop()
}

// reentryBackend binds a *testing.T to the shared guard so Controller can
// call the plain audio.Backend methods while reentry is still reported
// against the right test.
type reentryBackend struct {
	*reentryGuardBackend
	t *testing.T
}

func (r reentryBackend) Load(ctx context.Context, p string, v int) error {
	return r.reentryGuardBackend.guardedLoad(r.t, ctx, p, v)
}
func (r reentryBackend) Pause(v bool) error { return r.reentryGuardBackend.guardedPause(r.t, v) }
func (r reentryBackend) Volume(v int) error { return r.reentryGuardBackend.guardedVolume(r.t, v) }
func (r reentryBackend) Stop() error        { return r.reentryGuardBackend.guardedStop(r.t) }

func TestHW001_BackendReentryNeverConcurrent(t *testing.T) {
	c, _, id := setup(t)
	guard := &reentryGuardBackend{}
	c.backend = reentryBackend{reentryGuardBackend: guard, t: t}

	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	actions := []Command{
		{Action: "volume_delta", Value: 1},
		{Action: "pause"},
		{Action: "toggle"},
		{Action: "stop"},
		{Action: "folder", FolderID: id},
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = c.Execute(actions[(n+j)%len(actions)])
			}
		}(i)
	}
	wg.Wait()

	if guard.violated.Load() {
		t.Fatal("backend methods ran concurrently -- backendMu failed to serialize them")
	}
}

// --- CONTROLLER-AUDIT-001: a Seek() still in flight when a concurrent
// Next/Load switches to a different track must not later commit its
// (now stale) position onto the new track, nor persist it as the new
// track's resume position. ---

func TestControllerAudit001_StaleSeekDiscardedAfterConcurrentTrackChange(t *testing.T) {
	c, g, id := setupGated(t)
	g.disarm() // the initial folder load must complete immediately, ungated
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	// Give track A a known, seekable duration without relying on Run()'s
	// own ticker -- Tick() is a plain exported method, safe to call
	// directly and deterministically here.
	g.snapshot = audio.Snapshot{Position: 10, Duration: 100}
	c.Tick()
	if st := c.Status(); st.Duration != 100 {
		t.Fatalf("setup: expected duration 100, got %+v", st)
	}

	fp := &fakeProgress{}
	c.SetProgressRepository(fp)

	g.armSeek()
	seekDone := make(chan error, 1)
	go func() { seekDone <- c.Execute(Command{Action: "seek", Value: 50}) }()
	<-g.seekEntered // Seek(A) is now in flight, holding backendMu.

	// Let "next" claim a new generation and block on backendMu (still held
	// by the in-flight Seek) before releasing the seek -- polls the real
	// condition instead of guessing a sleep duration.
	genBefore := c.loadGeneration.Load()
	nextDone := make(chan error, 1)
	go func() { nextDone <- c.Execute(Command{Action: "next"}) }()
	deadline := time.Now().Add(2 * time.Second)
	for c.loadGeneration.Load() == genBefore {
		if time.Now().After(deadline) {
			t.Fatal("next never claimed a new generation within the deadline")
		}
		time.Sleep(time.Millisecond)
	}

	close(g.seekRelease) // the stale seek may now complete.
	waitFor(t, time.Second, "the stale seek", seekDone)
	waitFor(t, time.Second, "next", nextDone)

	st := c.Status()
	if st.Index != 1 {
		t.Fatalf("expected next to have switched to track index 1, got %+v", st)
	}
	if st.Position == 50 {
		t.Fatalf("stale seek position leaked into the new track's state: %+v", st)
	}
	if st.State == "error" {
		t.Fatalf("a discarded stale seek must not introduce an error state: %+v", st)
	}
	if fp.position == 50_000 {
		t.Fatalf("stale seek position was persisted to the resume DB: %+v", fp)
	}
}
