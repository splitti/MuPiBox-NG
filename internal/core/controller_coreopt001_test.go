package core

import (
	"context"
	"mupibox/internal/audio"
	"mupibox/internal/library"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestTickIntervalAdaptsToState is CORE-OPT-001's deterministic unit test
// for the adaptive-cadence decision itself: a pure function, no ticker, no
// sleep, no flakiness. Run()'s own use of it is covered separately by
// TestRunAdaptsTickRateAcrossStateTransitions below, which is the one place
// a real ticker is actually unavoidable.
func TestTickIntervalAdaptsToState(t *testing.T) {
	cases := []struct {
		name  string
		state string
		want  time.Duration
	}{
		{"playing uses the active interval", "playing", activeTickInterval},
		{"paused uses the slower interval", "paused", pausedTickInterval},
		{"stopped defaults to the active interval (Tick is already a no-op there)", "stopped", activeTickInterval},
		{"error defaults to the active interval (Tick is already a no-op there)", "error", activeTickInterval},
		{"an unrecognized state defaults to the active interval", "loading", activeTickInterval},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tickInterval(c.state); got != c.want {
				t.Fatalf("tickInterval(%q) = %v, want %v", c.state, got, c.want)
			}
		})
	}
}

// countingSimulated counts Snapshot() calls on top of the real
// audio.Simulated backend (fixed 180s duration, in-memory, no real I/O --
// safe for a timing-sensitive test), so the adaptive cadence can be
// observed by its actual effect on the backend call rate, not just the
// pure decision function above.
type countingSimulated struct {
	audio.Simulated
	calls int64
}

func (b *countingSimulated) Snapshot() (audio.Snapshot, error) {
	atomic.AddInt64(&b.calls, 1)
	return b.Simulated.Snapshot()
}
func (b *countingSimulated) count() int { return int(atomic.LoadInt64(&b.calls)) }

// TestRunAdaptsTickRateAcrossStateTransitions is CORE-OPT-001's end-to-end
// regression: Run()'s single reused ticker must actually slow down while
// paused and speed back up on resume, without losing a tick, spawning a
// second ticker/goroutine, or deadlocking. Deliberately the only test here
// that needs real wall-clock time (a few seconds total) -- bounds are kept
// generous to absorb scheduler/CI jitter rather than asserting exact
// counts; see inline comments for why each bound is where it is.
func TestRunAdaptsTickRateAcrossStateTransitions(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "1.wav"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	lib, e := library.Scan(dir)
	if e != nil {
		t.Fatal(e)
	}
	backend := &countingSimulated{}
	c, e := New(lib, backend, 100)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if e := c.Execute(Command{Action: "folder", FolderID: lib.Folders[0].ID}); e != nil {
		t.Fatal(e)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)

	// Playing: ~500ms cadence. 1.2s should see at least 2 ticks.
	time.Sleep(1200 * time.Millisecond)
	if n := backend.count(); n < 2 {
		t.Fatalf("expected at least 2 Snapshot calls within 1.2s while playing (500ms cadence), got %d", n)
	}

	if e := c.Execute(Command{Action: "pause"}); e != nil {
		t.Fatal(e)
	}
	baseline := backend.count()
	// Run only reconsiders the ticker's period *after* a tick has already
	// fired (see Run's doc comment), so up to one more tick at the old,
	// still-fast cadence can land right after pausing -- intentional,
	// bounded, not a bug. 2.5s total comfortably covers that one stale
	// fast tick plus at most one real 2s-cadence tick; still-500ms (a
	// regression) would instead produce ~5 calls in that window, clearly
	// over this bound.
	time.Sleep(2500 * time.Millisecond)
	if n := backend.count() - baseline; n > 3 {
		t.Fatalf("expected at most ~3 Snapshot calls in 2.5s while paused (2s cadence), got %d -- did the ticker fail to slow down?", n)
	}

	if e := c.Execute(Command{Action: "toggle"}); e != nil {
		t.Fatal(e)
	}
	resumedBaseline := backend.count()
	// Symmetric worst case: the ticker can still be mid-way through one
	// stale slow (2s) tick when resume happens, before Run notices
	// "playing" again and resets back to 500ms. 3s total comfortably
	// covers that one stale slow tick plus several fast ones afterwards;
	// staying stuck at the slow cadence (a regression) would instead
	// produce at most ~2 calls in that window.
	time.Sleep(3000 * time.Millisecond)
	if n := backend.count() - resumedBaseline; n < 3 {
		t.Fatalf("expected the cadence to speed back up to ~500ms within 3s of resuming, got only %d Snapshot calls", n)
	}
}
