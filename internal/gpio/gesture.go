package gpio

import (
	"errors"
	"sync"
	"time"
)

// Press says which contacts of a key were used: the first, the second or,
// for a double key, both together.
type Press int

const (
	PressA  Press = 1
	PressB  Press = 2
	PressAB Press = PressA | PressB
)

// KeyLine is one contact of a key.
type KeyLine struct {
	Offset    int
	Pull      PullMode
	ActiveLow bool
}

// KeyConfig is a key with one contact, or a double key with two.
type KeyConfig struct {
	ChipPath string
	Lines    []KeyLine
	Hold     time.Duration // from here on a press is long
	Repeat   bool          // repeat while held, never for both together
	// HasLong lists the presses with an action of their own for holding.
	// Without one the short action of a single key runs at once.
	HasLong map[Press]bool
}

const (
	keySettle         = 20 * time.Millisecond // contacts bounce for a few ms
	keyRepeatInterval = 250 * time.Millisecond
)

// Key turns the edges of one key into short and long presses.
type Key struct {
	cfg   KeyConfig
	on    func(press Press, long bool)
	lines []Line
	stop  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup
}

// NewKey opens the lines. on runs in the key's own goroutine; edges that
// arrive meanwhile are read afterwards.
func NewKey(backend Backend, cfg KeyConfig, on func(press Press, long bool)) (*Key, error) {
	if backend == nil || on == nil || len(cfg.Lines) < 1 || len(cfg.Lines) > 2 || cfg.Hold <= 0 {
		return nil, errors.New("invalid gpio key")
	}
	k := &Key{cfg: cfg, on: on, stop: make(chan struct{})}
	for _, l := range cfg.Lines {
		line, err := backend.OpenInputLine(cfg.ChipPath, l.Offset, l.Pull, l.ActiveLow)
		if err != nil {
			_ = k.Close()
			return nil, err
		}
		k.lines = append(k.lines, line)
	}
	k.wg.Add(1)
	go k.watch()
	return k, nil
}

func (k *Key) Close() error {
	var first error
	k.once.Do(func() {
		close(k.stop)
		for _, line := range k.lines {
			if err := line.Close(); err != nil && first == nil {
				first = err
			}
		}
		k.wg.Wait()
	})
	return first
}

func (k *Key) watch() {
	defer k.wg.Done()
	edges := [2]<-chan Edge{k.lines[0].Edges()}
	if len(k.lines) == 2 {
		edges[1] = k.lines[1].Edges()
	}
	var (
		raw, down Press // last edge seen, and the settled state
		press     Press // contacts used since the first one went down
		fired     bool  // this press already did something
		unknown   bool  // a contact could not be read: wait for its release
	)
	settle, hold := stoppedTimer(), stoppedTimer()
	defer settle.Stop()
	defer hold.Stop()

	// state prefers what the contact is now over the last edge: a lost
	// release must not leave the volume running up.
	state := func() Press {
		now := raw
		for i, line := range k.lines {
			reader, ok := line.(pressedReader)
			if !ok {
				continue
			}
			bit := Press(1 << i)
			pressed, err := reader.Pressed()
			unknown = err != nil
			if err != nil {
				return 0
			}
			now &^= bit
			if pressed {
				now |= bit
			}
		}
		return now
	}
	change := func(now Press) {
		if now == down {
			return
		}
		added := now &^ down
		down = now
		switch {
		case now == 0:
			hold.Stop()
			if press != 0 && !fired && !unknown {
				k.on(press, false)
			}
			press, fired = 0, false
		case added != 0 && !fired:
			press |= added
			if len(k.lines) == 1 && !k.cfg.HasLong[press] {
				fired = true
				k.on(press, false)
			}
			hold.Reset(k.cfg.Hold)
		}
	}
	edge := func(i int, e Edge) {
		bit := Press(1 << i)
		raw &^= bit
		if e.Pressed {
			raw |= bit
		}
		settle.Reset(keySettle)
	}
	for {
		select {
		case <-k.stop:
			return
		case e, ok := <-edges[0]:
			if !ok {
				return
			}
			edge(0, e)
		case e, ok := <-edges[1]:
			if !ok {
				return
			}
			edge(1, e)
		case <-settle.C:
			change(state())
		case <-hold.C:
			if now := state(); now != press {
				// Released, or only one of two still held.
				change(now)
				continue
			}
			long := k.cfg.HasLong[press]
			repeat := k.cfg.Repeat && press != PressAB
			if !long && !repeat {
				continue
			}
			fired = true
			k.on(press, long)
			if repeat {
				hold.Reset(keyRepeatInterval)
			}
		}
	}
}

func stoppedTimer() *time.Timer {
	t := time.NewTimer(time.Hour)
	t.Stop()
	return t
}
