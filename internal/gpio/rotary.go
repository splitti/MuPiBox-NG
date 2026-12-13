package gpio

import (
	"errors"
	"sync"
	"time"
)

// RotaryConfig describes a standard two-channel quadrature encoder.
type RotaryConfig struct {
	ChipPath        string
	ClockOffset     int
	DataOffset      int
	Pull            PullMode
	InvertDirection bool
	DebounceMS      int
}

// RotaryManager converts the quadrature state machine into one signed step
// per full detent. +1/-1 are intentionally hardware-neutral; the server maps
// them to volume up/down and InvertDirection handles reversed wiring.
type RotaryManager struct {
	onStep func(int)
	mu     sync.Mutex
	lines  []Line
	stop   chan struct{}
	wg     sync.WaitGroup

	stateMu  sync.Mutex
	state    uint8
	accum    int
	lastAt   [2]time.Time
	debounce time.Duration
	invert   bool
}

var rotaryTransition = [16]int{
	0, -1, 1, 0,
	1, 0, 0, -1,
	-1, 0, 0, 1,
	0, 1, -1, 0,
}

func NewRotaryManager(backend Backend, cfg RotaryConfig, onStep func(int)) (*RotaryManager, error) {
	if backend == nil {
		return nil, errors.New("gpio backend is required")
	}
	if onStep == nil {
		onStep = func(int) {}
	}
	initial := uint8(0)
	if cfg.Pull == PullUp {
		initial = 3
	}
	m := &RotaryManager{
		onStep: onStep, stop: make(chan struct{}), state: initial,
		debounce: time.Duration(cfg.DebounceMS) * time.Millisecond,
		invert:   cfg.InvertDirection,
	}
	for _, offset := range []int{cfg.ClockOffset, cfg.DataOffset} {
		line, err := backend.OpenInputLine(cfg.ChipPath, offset, cfg.Pull, false)
		if err != nil {
			_ = m.Close()
			return nil, err
		}
		m.lines = append(m.lines, line)
	}
	m.wg.Add(1)
	go m.watch()
	return m, nil
}

// watch owns the quadrature state machine. Both GPIO channels are consumed
// in one goroutine so state transitions can never race each other.
func (m *RotaryManager) watch() {
	defer m.wg.Done()
	clockEdges, dataEdges := m.lines[0].Edges(), m.lines[1].Edges()
	for {
		select {
		case <-m.stop:
			return
		case edge, ok := <-clockEdges:
			if !ok {
				return
			}
			m.acceptEdge(0, edge)
		case edge, ok := <-dataEdges:
			if !ok {
				return
			}
			m.acceptEdge(1, edge)
		}
	}
}

func (m *RotaryManager) acceptEdge(channel int, edge Edge) {
	m.stateMu.Lock()
	if m.debounce > 0 && !m.lastAt[channel].IsZero() && edge.At.Sub(m.lastAt[channel]) < m.debounce {
		m.stateMu.Unlock()
		return
	}
	m.lastAt[channel] = edge.At
	old := m.state
	bit := uint8(1 << (1 - channel))
	if edge.Pressed {
		m.state |= bit
	} else {
		m.state &^= bit
	}
	delta := rotaryTransition[(old<<2)|m.state]
	if m.invert {
		delta = -delta
	}
	m.accum += delta
	step := 0
	if m.accum >= 4 {
		step, m.accum = 1, 0
	} else if m.accum <= -4 {
		step, m.accum = -1, 0
	}
	m.stateMu.Unlock()
	if step != 0 {
		m.onStep(step)
	}
}

func (m *RotaryManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case <-m.stop:
		return nil
	default:
		close(m.stop)
	}
	var firstErr error
	for _, line := range m.lines {
		if err := line.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	m.wg.Wait()
	return firstErr
}
