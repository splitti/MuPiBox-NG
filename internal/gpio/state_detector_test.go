package gpio

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type contactLine struct {
	events chan Edge
	value  atomic.Bool
	fail   atomic.Bool
}

func (l *contactLine) Edges() <-chan Edge { return l.events }
func (l *contactLine) Close() error       { return nil }
func (l *contactLine) Pressed() (bool, error) {
	if l.fail.Load() {
		return false, errors.New("read failed")
	}
	return l.value.Load(), nil
}
func (l *contactLine) set(v bool) { l.value.Store(v); l.events <- Edge{Pressed: v, At: time.Now()} }

type contactBackend struct{ line *contactLine }

func (b contactBackend) OpenInputLine(string, int, PullMode, bool) (Line, error) { return b.line, nil }
func awaitContact(t *testing.T, events <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-events:
		if got != want {
			t.Fatalf("got %v want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("missing contact notification")
	}
}
func noContact(t *testing.T, events <-chan bool) {
	t.Helper()
	select {
	case v := <-events:
		t.Fatalf("unexpected state %v", v)
	case <-time.After(100 * time.Millisecond):
	}
}
func TestHeadphoneDetectorStartupBounceAndBothEdges(t *testing.T) {
	for _, initial := range []bool{false, true} {
		l := &contactLine{events: make(chan Edge, 16)}
		l.value.Store(initial)
		events := make(chan bool, 16)
		d, err := NewStateDetector(contactBackend{l}, ButtonConfig{DebounceMS: 40}, func(_ context.Context, b bool) error { events <- b; return nil })
		if err != nil {
			t.Fatal(err)
		}
		awaitContact(t, events, initial)
		l.set(!initial)
		l.set(initial)
		noContact(t, events)
		l.set(!initial)
		l.set(initial)
		l.set(!initial)
		awaitContact(t, events, !initial)
		l.set(!initial)
		noContact(t, events)
		l.set(initial)
		awaitContact(t, events, initial)
		d.Close()
		d.Close()
	}
}
func TestHeadphoneDetectorReadFailureDoesNotSwitch(t *testing.T) {
	l := &contactLine{events: make(chan Edge, 16)}
	l.fail.Store(true)
	events := make(chan bool, 16)
	d, err := NewStateDetector(contactBackend{l}, ButtonConfig{DebounceMS: 10}, func(_ context.Context, b bool) error { events <- b; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	noContact(t, events)
	if s := d.Status(); s.Known || s.Error == "" {
		t.Fatalf("unexpected status %+v", s)
	}
	l.fail.Store(false)
	l.set(true)
	awaitContact(t, events, true)
}
func TestHeadphoneDetectorCloseCancelsCallback(t *testing.T) {
	l := &contactLine{events: make(chan Edge, 16)}
	started := make(chan struct{})
	d, err := NewStateDetector(contactBackend{l}, ButtonConfig{}, func(ctx context.Context, _ bool) error { close(started); <-ctx.Done(); return ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("callback not started")
	}
	done := make(chan struct{})
	go func() { d.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close blocked")
	}
}
