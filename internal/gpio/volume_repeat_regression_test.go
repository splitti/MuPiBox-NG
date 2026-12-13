package gpio

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Models the kernel's already logical edge events and independently
// readable current state, including a lost release notification.
type repeatStateBackend struct {
	line *repeatStateLine
}

func (b repeatStateBackend) OpenInputLine(string, int, PullMode, bool) (Line, error) {
	return b.line, nil
}

type repeatStateLine struct {
	events chan Edge
	active atomic.Bool
	fail   atomic.Bool
}

func (l *repeatStateLine) Edges() <-chan Edge { return l.events }
func (l *repeatStateLine) Close() error       { return nil }
func (l *repeatStateLine) Pressed() (bool, error) {
	if l.fail.Load() {
		return false, errors.New("GPIO read failed")
	}
	return l.active.Load(), nil
}

func TestVolumeRepeatRequiresCurrentActiveLevel(t *testing.T) {
	for _, action := range []ButtonAction{ActionVolumeUp, ActionVolumeDown} {
		for _, mode := range []string{"released", "read-error"} {
			t.Run(string(action)+"/"+mode, func(t *testing.T) {
				line := &repeatStateLine{events: make(chan Edge, 8)}
				rec := newPressRecorder()
				m, err := NewButtonManager(repeatStateBackend{line}, []ButtonConfig{
					{Action: action, Offset: 6, Pull: PullUp, ActiveLow: true, DebounceMS: 80},
				}, rec.record)
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()

				line.active.Store(true)
				line.events <- Edge{Pressed: true, At: time.Now()}
				waitUntilGPIO(t, 2*time.Second, func() bool { return rec.get(action) >= 2 })
				// No release edge is delivered. A value read must still stop repeat.
				if mode == "read-error" {
					line.fail.Store(true)
				} else {
					line.active.Store(false)
				}
				time.Sleep(longPressRepeatInterval + 50*time.Millisecond)
				count := rec.get(action)
				time.Sleep(2 * longPressRepeatInterval)
				if got := rec.get(action); got != count {
					t.Fatalf("repeat continued without confirmed active state: %d -> %d", count, got)
				}
			})
		}
	}
}

func TestVolumeReleasedEdgeCannotStartRepeat(t *testing.T) {
	for _, action := range []ButtonAction{ActionVolumeUp, ActionVolumeDown} {
		t.Run(string(action), func(t *testing.T) {
			line := &repeatStateLine{events: make(chan Edge, 8)}
			rec := newPressRecorder()
			m, err := NewButtonManager(repeatStateBackend{line}, []ButtonConfig{
				{Action: action, Offset: 5, Pull: PullUp, ActiveLow: true, DebounceMS: 80},
			}, rec.record)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			line.events <- Edge{Pressed: false, At: time.Now()}
			time.Sleep(longPressRepeatDelay + longPressRepeatInterval)
			if got := rec.get(action); got != 0 {
				t.Fatalf("release caused %d volume steps", got)
			}
			line.active.Store(true)
			line.events <- Edge{Pressed: true, At: time.Now()}
			waitUntilGPIO(t, time.Second, func() bool { return rec.get(action) == 1 })
			line.active.Store(false)
			line.events <- Edge{Pressed: false, At: time.Now()}
			time.Sleep(longPressRepeatDelay + longPressRepeatInterval)
			if got := rec.get(action); got != 1 {
				t.Fatalf("short press caused %d volume steps", got)
			}
		})
	}
}
