package gpio

import "sync"

// SimulatedBackend is an in-memory Backend for unit tests and for running
// the whole stack without real GPIO hardware (mirrors internal/audio's
// Simulated backend pattern). Test code drives it via Inject on the Line
// returned by OpenInputLine, exactly modeling a real interrupt: each
// Inject call delivers one Edge to the watcher goroutine.
type SimulatedBackend struct {
	mu      sync.Mutex
	lines   []*SimulatedLine
	outputs []*SimulatedOutputLine
}

func (b *SimulatedBackend) OpenInputLine(chipPath string, offset int, pull PullMode, activeLow bool) (Line, error) {
	line := &SimulatedLine{
		chipPath: chipPath, offset: offset, pull: pull, activeLow: activeLow,
		events: make(chan Edge, 8),
	}
	b.mu.Lock()
	b.lines = append(b.lines, line)
	b.mu.Unlock()
	return line, nil
}

// Lines returns every line opened so far, for tests that need to inject
// edges from outside without having kept the original Line reference.
func (b *SimulatedBackend) Lines() []*SimulatedLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*SimulatedLine{}, b.lines...)
}

type SimulatedLine struct {
	chipPath  string
	offset    int
	pull      PullMode
	activeLow bool

	closeOnce sync.Once
	events    chan Edge
}

func (l *SimulatedLine) Edges() <-chan Edge { return l.events }

func (l *SimulatedLine) Close() error {
	l.closeOnce.Do(func() { close(l.events) })
	return nil
}

// Inject delivers one edge as if the physical line had just transitioned.
// Safe to call after Close (silently dropped) so test goroutines never
// need to coordinate shutdown ordering with the manager under test.
func (l *SimulatedLine) Inject(edge Edge) {
	defer func() { recover() }() // send on a closed channel after Close(); dropping it is correct here
	select {
	case l.events <- edge:
	default:
	}
}

// OpenOutputLine implements OutputBackend for hardware-free tests.
func (b *SimulatedBackend) OpenOutputLine(chipPath string, offset int, initial bool) (OutputLine, error) {
	line := &SimulatedOutputLine{chipPath: chipPath, offset: offset, value: initial}
	b.mu.Lock()
	b.outputs = append(b.outputs, line)
	b.mu.Unlock()
	return line, nil
}

// OutputLines returns every simulated output opened so far.
func (b *SimulatedBackend) OutputLines() []*SimulatedOutputLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*SimulatedOutputLine{}, b.outputs...)
}

type SimulatedOutputLine struct {
	mu       sync.Mutex
	chipPath string
	offset   int
	value    bool
	closed   bool
	history  []bool
}

func (l *SimulatedOutputLine) Set(value bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.value = value
	l.history = append(l.history, value)
	return nil
}

func (l *SimulatedOutputLine) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	return nil
}

func (l *SimulatedOutputLine) Value() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.value
}
