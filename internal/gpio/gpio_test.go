package gpio

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

func waitUntilGPIO(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

type pressRecorder struct {
	mu    sync.Mutex
	count map[ButtonAction]int
}

func newPressRecorder() *pressRecorder { return &pressRecorder{count: map[ButtonAction]int{}} }
func (r *pressRecorder) record(a ButtonAction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count[a]++
}
func (r *pressRecorder) get(a ButtonAction) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count[a]
}

func TestButtonManagerInvokesOnPressForEachDebouncedPress(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPlayPause, ChipPath: "/dev/gpiochip0", Offset: 17, Pull: PullUp, ActiveLow: true, DebounceMS: 50},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	now := time.Now()
	line.Inject(Edge{Pressed: true, At: now})
	waitUntilGPIO(t, time.Second, func() bool { return rec.get(ActionPlayPause) == 1 })
}

func TestButtonManagerDebouncesRapidRepeats(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionNext, ChipPath: "/dev/gpiochip0", Offset: 22, Pull: PullUp, ActiveLow: true, DebounceMS: 200},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	base := time.Now()
	line.Inject(Edge{Pressed: true, At: base})
	line.Inject(Edge{Pressed: true, At: base.Add(20 * time.Millisecond)})
	line.Inject(Edge{Pressed: true, At: base.Add(40 * time.Millisecond)})
	waitUntilGPIO(t, time.Second, func() bool { return rec.get(ActionNext) >= 1 })
	time.Sleep(100 * time.Millisecond)
	if got := rec.get(ActionNext); got != 1 {
		t.Fatalf("expected exactly 1 press within the debounce window, got %d", got)
	}

	line.Inject(Edge{Pressed: true, At: base.Add(300 * time.Millisecond)})
	waitUntilGPIO(t, time.Second, func() bool { return rec.get(ActionNext) == 2 })
}

func TestButtonManagerReleaseDoesNotTriggerOnPress(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPrevious, ChipPath: "/dev/gpiochip0", Offset: 23, Pull: PullUp, ActiveLow: true},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	line.Inject(Edge{Pressed: false, At: time.Now()})
	time.Sleep(100 * time.Millisecond)
	if got := rec.get(ActionPrevious); got != 0 {
		t.Fatalf("expected a release edge to never call onPress, got %d calls", got)
	}
}

func TestButtonManagerVolumeRepeatsWhileHeld(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionVolumeUp, ChipPath: "/dev/gpiochip0", Offset: 24, Pull: PullUp, ActiveLow: true},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	line.Inject(Edge{Pressed: true, At: time.Now()})
	// longPressRepeatDelay(500ms) + a couple of longPressRepeatInterval(250ms)
	// ticks; generous margin for CPU contention under -race.
	waitUntilGPIO(t, 3*time.Second, func() bool { return rec.get(ActionVolumeUp) >= 3 })
}

func TestButtonManagerNonVolumeActionDoesNotRepeat(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPlayPause, ChipPath: "/dev/gpiochip0", Offset: 25, Pull: PullUp, ActiveLow: true},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	line.Inject(Edge{Pressed: true, At: time.Now()})
	waitUntilGPIO(t, time.Second, func() bool { return rec.get(ActionPlayPause) == 1 })
	time.Sleep(1200 * time.Millisecond) // well past longPressRepeatDelay+interval
	if got := rec.get(ActionPlayPause); got != 1 {
		t.Fatalf("expected play_pause to fire exactly once (no repeat), got %d", got)
	}
}

func TestButtonManagerReleaseStopsVolumeRepeat(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionVolumeDown, ChipPath: "/dev/gpiochip0", Offset: 26, Pull: PullUp, ActiveLow: true},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	line.Inject(Edge{Pressed: true, At: time.Now()})
	waitUntilGPIO(t, time.Second, func() bool { return rec.get(ActionVolumeDown) >= 1 })
	line.Inject(Edge{Pressed: false, At: time.Now()})
	time.Sleep(50 * time.Millisecond)
	countAtRelease := rec.get(ActionVolumeDown)
	time.Sleep(1 * time.Second)
	if got := rec.get(ActionVolumeDown); got != countAtRelease {
		t.Fatalf("expected repeats to stop after release: had %d at release, now %d", countAtRelease, got)
	}
}

func TestNewButtonManagerFailsCleanlyAndClosesOpenedLinesOnPartialFailure(t *testing.T) {
	backend := &failingAfterNBackend{failAfter: 1}
	_, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPlayPause, ChipPath: "/dev/gpiochip0", Offset: 17},
		{Action: ActionNext, ChipPath: "/dev/gpiochip0", Offset: 18}, // this one fails
	}, func(ButtonAction) {})
	if err == nil {
		t.Fatal("expected an error from the failing second line")
	}
	if !backend.firstLine.closed {
		t.Fatal("expected the already-opened first line to be closed on partial failure")
	}
}

type failingAfterNBackend struct {
	opened    int
	failAfter int
	firstLine *trackingLine
}

func (b *failingAfterNBackend) OpenInputLine(chipPath string, offset int, pull PullMode, activeLow bool) (Line, error) {
	b.opened++
	if b.opened > b.failAfter {
		return nil, errSimulatedOpenFailure
	}
	line := &trackingLine{events: make(chan Edge)}
	b.firstLine = line
	return line, nil
}

type trackingLine struct {
	events chan Edge
	closed bool
}

func (l *trackingLine) Edges() <-chan Edge { return l.events }
func (l *trackingLine) Close() error       { l.closed = true; return nil }

var errSimulatedOpenFailure = &simulatedOpenFailure{}

type simulatedOpenFailure struct{}

func (*simulatedOpenFailure) Error() string { return "simulated open failure" }

func TestButtonManagerCloseStopsAllGoroutinesAndIsIdempotent(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPlayPause, ChipPath: "/dev/gpiochip0", Offset: 17},
		{Action: ActionNext, ChipPath: "/dev/gpiochip0", Offset: 18},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close must be a safe no-op, got %v", err)
	}
}

func TestButtonManagerCloseLeavesNoWatcherGoroutinesRunning(t *testing.T) {
	before := runtime.NumGoroutine()
	backend := &SimulatedBackend{}
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionPlayPause, ChipPath: "/dev/gpiochip0", Offset: 17},
		{Action: ActionNext, ChipPath: "/dev/gpiochip0", Offset: 18},
		{Action: ActionPrevious, ChipPath: "/dev/gpiochip0", Offset: 19},
	}, func(ButtonAction) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	waitUntilGPIO(t, time.Second, func() bool { return runtime.NumGoroutine() <= before+1 })
}

func TestButtonManagerReleaseAfterRepeatStartedStopsAllFutureRepeats(t *testing.T) {
	backend := &SimulatedBackend{}
	rec := newPressRecorder()
	m, err := NewButtonManager(backend, []ButtonConfig{
		{Action: ActionVolumeUp, ChipPath: "/dev/gpiochip0", Offset: 24, Pull: PullUp, ActiveLow: true},
	}, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	line := backend.Lines()[0]
	line.Inject(Edge{Pressed: true, At: time.Now()})
	waitUntilGPIO(t, 2*time.Second, func() bool { return rec.get(ActionVolumeUp) >= 2 })

	line.Inject(Edge{Pressed: false, At: time.Now()})
	time.Sleep(40 * time.Millisecond)
	countAtRelease := rec.get(ActionVolumeUp)
	time.Sleep(900 * time.Millisecond)
	if got := rec.get(ActionVolumeUp); got != countAtRelease {
		t.Fatalf("repeat chain survived release after it had already started: had %d at release, now %d", countAtRelease, got)
	}
}
