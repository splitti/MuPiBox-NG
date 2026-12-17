package gpio

import (
	"context"
	"errors"
	"sync"
	"time"
)

// StateDetector observes a maintained contact, not a momentary button.
// A quiet-period timer coalesces bounce; read the actual logical line
// after the timer and notify only on initial state or a stable change.
type StateDetector struct {
	line   Line
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	status DetectorStatus
	once   sync.Once
}
type DetectorStatus struct {
	Known    bool   `json:"known"`
	Inserted bool   `json:"inserted"`
	Error    string `json:"error,omitempty"`
}

func (d *StateDetector) Status() DetectorStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}
func (d *StateDetector) setStatus(s DetectorStatus) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status = s
}
func NewStateDetector(backend Backend, cfg ButtonConfig, onState func(context.Context, bool) error) (*StateDetector, error) {
	line, err := backend.OpenInputLine(cfg.ChipPath, cfg.Offset, cfg.Pull, cfg.ActiveLow)
	if err != nil {
		return nil, err
	}
	reader, ok := line.(pressedReader)
	if !ok {
		_ = line.Close()
		return nil, errors.New("GPIO initial state unavailable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &StateDetector{line: line, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(d.done)
		defer line.Close()
		delay := time.Duration(cfg.DebounceMS) * time.Millisecond
		timer := time.NewTimer(delay)
		defer timer.Stop()
		var tick <-chan time.Time = timer.C
		var known, last bool
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-line.Edges():
				if !ok {
					d.setStatus(DetectorStatus{Error: "GPIO input closed"})
					return
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(delay)
				tick = timer.C
			case <-tick:
				tick = nil
				state, err := reader.Pressed()
				if err != nil {
					d.setStatus(DetectorStatus{Error: err.Error()})
					known = false
					continue
				}
				if known && last == state {
					continue
				}
				known, last = true, state
				status := DetectorStatus{Known: true, Inserted: state}
				if err := onState(ctx, state); err != nil {
					status.Error = err.Error()
				}
				d.setStatus(status)
			}
		}
	}()
	return d, nil
}
func (d *StateDetector) Close() {
	d.once.Do(func() { d.cancel(); <-d.done })
}
