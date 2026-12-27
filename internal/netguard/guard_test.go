package netguard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type box struct {
	config   string // the "network configuration"
	boot     string
	up       atomic.Int64 // extra uptime
	start    time.Time
	restores atomic.Int32
	fail     atomic.Int32 // restores that fail first
}

func newBox(t *testing.T) *box {
	b := &box{config: filepath.Join(t.TempDir(), "interfaces"), boot: "boot-1", start: time.Now()}
	b.set(t, "old")
	return b
}
func (b *box) set(t *testing.T, v string) {
	t.Helper()
	if err := os.WriteFile(b.config, []byte(v), 0o600); err != nil {
		t.Fatal(err)
	}
}
func (b *box) is(t *testing.T, want string) {
	t.Helper()
	if raw, _ := os.ReadFile(b.config); string(raw) != want {
		t.Fatalf("configuration %q, want %q", raw, want)
	}
}
func (b *box) guard(dir string) *Guard {
	return &Guard{Dir: dir, Limit: time.Minute, Confirm: time.Minute, RetryGap: time.Millisecond,
		Uptime: func() time.Duration { return time.Since(b.start) + time.Duration(b.up.Load()) },
		BootID: func() string { return b.boot },
		Snapshot: func(dir string) error {
			raw, err := os.ReadFile(b.config)
			return errors.Join(err, os.WriteFile(filepath.Join(dir, "f"), raw, 0o600))
		},
		Restore: func(_ context.Context, dir string) error {
			b.restores.Add(1)
			raw, err := os.ReadFile(filepath.Join(dir, "f"))
			if err != nil {
				return err
			}
			if b.fail.Add(-1) >= 0 {
				return errors.New("no path")
			}
			return os.WriteFile(b.config, raw, 0o600)
		}}
}
func settle(t *testing.T, g *Guard) *Change {
	t.Helper()
	for range 500 {
		if c, open := g.Status(); !open && c != nil {
			return c
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("change stays open")
	return nil
}
func begin(t *testing.T, g *Guard) (context.Context, string) {
	t.Helper()
	id, err := g.Begin("enable", "eth1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := g.Context(id)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, id
}

func TestKeepAndTakeBack(t *testing.T) {
	b, dir := newBox(t), t.TempDir()
	g := b.guard(dir)
	_, id := begin(t, g)
	b.set(t, "new")
	if _, err := g.Begin("disable", "eth0"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second change: %v", err)
	}
	if err := g.Keep(id); !errors.Is(err, ErrTooEarly) {
		t.Fatalf("confirmed before it was applied: %v", err)
	}
	if err := g.Applied(id, true); err != nil {
		t.Fatal(err)
	}
	if err := g.Keep("other"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("foreign confirmation: %v", err)
	}
	if err := g.Keep(id); err != nil {
		t.Fatal(err)
	}
	if c := settle(t, g); c.Phase != Kept || c.ID != id {
		t.Fatalf("%+v", c)
	}
	b.is(t, "new")
	if _, err := os.Stat(filepath.Join(dir, snapshotDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the copy with the Wi-Fi keys is still there")
	}

	ctx, id := begin(t, g)
	b.set(t, "newer")
	if err := g.TakeBack(id, "failed"); err != nil {
		t.Fatal(err)
	}
	if c := settle(t, g); c.Phase != Restored || c.Reason != "failed" || ctx.Err() == nil {
		t.Fatalf("%+v, work still running: %v", c, ctx.Err() == nil)
	}
	b.is(t, "new")
	if err := g.Applied(id, false); !errors.Is(err, ErrUnknown) {
		t.Fatalf("late end of the work: %v", err)
	}
}

func TestStatusAnswersWhileTheConfigurationIsCopied(t *testing.T) {
	b := newBox(t)
	g := b.guard(t.TempDir())
	entered, proceed := make(chan struct{}), make(chan struct{})
	copyAll := g.Snapshot
	g.Snapshot = func(dir string) error { close(entered); <-proceed; return copyAll(dir) }
	done := make(chan string)
	go func() { id, _ := g.Begin("enable", "eth1"); done <- id }()
	<-entered
	c, open := g.Status()
	if !open || c.Phase != Preparing {
		t.Fatalf("%+v %v", c, open)
	}
	if err := g.TakeBack(c.ID, "failed"); !errors.Is(err, ErrTooEarly) {
		t.Fatal(err)
	}
	if _, err := g.Begin("disable", "eth0"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	close(proceed)
	id := <-done
	if err := g.Cancel(id); !errors.Is(err, ErrTooEarly) {
		t.Fatalf("cancelled in the middle of the work: %v", err)
	}
	if err := g.Applied(id, true); err != nil {
		t.Fatal(err)
	}
	if err := g.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if c := settle(t, g); c.Phase != Restored || c.Reason != "cancelled" {
		t.Fatalf("%+v", c)
	}
}

// Power fails right after the confirmation, before the record is gone.
func TestConfirmedStaysConfirmed(t *testing.T) {
	b, dir := newBox(t), t.TempDir()
	g := b.guard(dir)
	_, id := begin(t, g)
	b.set(t, "new")
	if err := g.Applied(id, true); err != nil {
		t.Fatal(err)
	}
	record, _ := os.ReadFile(filepath.Join(dir, pendingFile))
	if err := g.Keep(id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pendingFile), record, 0o600); err != nil {
		t.Fatal(err)
	}
	b.boot = "boot-2"
	again := b.guard(dir)
	again.Recover()
	if c, open := again.Status(); open || c.Phase != Kept || b.restores.Load() != 0 {
		t.Fatalf("%+v %v", c, open)
	}
	b.is(t, "new")
}

func TestDeadlines(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		b := newBox(t)
		g := b.guard(t.TempDir())
		want := "timeout"
		if confirm {
			g.Confirm, want = 30*time.Millisecond, "unconfirmed"
		} else {
			g.Limit = 30 * time.Millisecond
		}
		_, id := begin(t, g)
		b.set(t, "new")
		if confirm {
			if err := g.Applied(id, true); err != nil {
				t.Fatal(err)
			}
		}
		if c := settle(t, g); c.Phase != Restored || c.Reason != want {
			t.Fatalf("%+v", c)
		}
		b.is(t, "old")
		if err := g.Keep(id); !errors.Is(err, ErrUnknown) {
			t.Fatalf("confirmed after the restore: %v", err)
		}
	}
}

func TestAgentAndBoxRestarts(t *testing.T) {
	for name, c := range map[string]struct {
		waiting, reboot bool
		want, reason    string
	}{
		"agent dies at work":            {false, false, "old", "interrupted"},
		"agent dies while it waits":     {true, false, "new", ""},
		"power cut at work":             {false, true, "old", "reboot"},
		"power cut before confirmation": {true, true, "old", "reboot"},
	} {
		t.Run(name, func(t *testing.T) {
			b, dir := newBox(t), t.TempDir()
			g := b.guard(dir)
			_, id := begin(t, g)
			b.set(t, "new")
			if c.waiting {
				if err := g.Applied(id, true); err != nil {
					t.Fatal(err)
				}
			}
			g.timer.Stop() // gone with the process
			if c.reboot {
				b.boot = "boot-2"
			}
			again := b.guard(dir)
			again.Recover()
			if c.reason == "" {
				if err := again.Keep(id); err != nil {
					t.Fatal(err)
				}
			}
			if last := settle(t, again); last.Reason != c.reason {
				t.Fatalf("%+v", last)
			}
			b.is(t, c.want)
			// The result outlives the agent, so the backend can catch up.
			third := b.guard(dir)
			third.Recover()
			if last, open := third.Status(); open || last == nil || last.ID != id {
				t.Fatalf("%+v %v", last, open)
			}
		})
	}
}

func TestExpiredWhileTheAgentWasDown(t *testing.T) {
	b, dir := newBox(t), t.TempDir()
	g := b.guard(dir)
	_, id := begin(t, g)
	b.set(t, "new")
	if err := g.Applied(id, true); err != nil {
		t.Fatal(err)
	}
	g.timer.Stop()
	b.up.Store(int64(time.Hour))
	again := b.guard(dir)
	again.Recover()
	if c := settle(t, again); c.Phase != Restored {
		t.Fatalf("%+v", c)
	}
	b.is(t, "old")
}

func TestRestoreIsRepeatedAndNothingStartsWithoutACopy(t *testing.T) {
	b := newBox(t)
	g := b.guard(t.TempDir())
	b.fail.Store(2)
	_, id := begin(t, g)
	b.set(t, "new")
	_ = g.TakeBack(id, "failed")
	if c := settle(t, g); c.Phase != Restored || b.restores.Load() != 3 {
		t.Fatalf("%+v after %d attempts", c, b.restores.Load())
	}
	b.is(t, "old")
	b.fail.Store(99)
	_, id = begin(t, g)
	_ = g.TakeBack(id, "failed")
	time.Sleep(10 * time.Millisecond)
	for range 200 {
		if c, open := g.Status(); !open && c.ID == id {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c, _ := g.Status(); c.Phase != RestoreFailed || c.ID != id {
		t.Fatalf("%+v", c)
	}
	// The next start of the box tries again.
	b.fail.Store(0)
	b.boot = "boot-2"
	again := b.guard(g.Dir)
	again.Recover()
	for range 200 {
		if !again.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c, _ := again.Status(); c.Phase != Restored {
		t.Fatalf("%+v", c)
	}
	b.is(t, "old")
	// Restored, but the router is off: nothing is left to repeat at the next
	// start, which could undo something newer.
	again.Restore = func(context.Context, string) error { return ErrUnproven }
	_, id = begin(t, again)
	_ = again.TakeBack(id, "failed")
	for range 200 {
		if !again.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c, _ := again.Status(); c.Phase != RestoreFailed || c.ID != id {
		t.Fatalf("%+v", c)
	}
	if left, _ := filepath.Glob(filepath.Join(g.Dir, "[ps]*")); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}

	g.Snapshot = func(string) error { return errors.New("card full") }
	if _, err := g.Begin("enable", "eth1"); err == nil || g.Busy() {
		t.Fatal("a change started without a copy")
	}
}
