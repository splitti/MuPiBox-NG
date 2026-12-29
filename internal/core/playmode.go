package core

import (
	"errors"
	"log"
	"math/rand/v2"
	"slices"
	"time"

	"mupibox/internal/library"
)

// Repeat modes. The empty string in Status means "off".
const (
	RepeatOff = "off"
	RepeatAll = "all"
	RepeatOne = "one"
)

// What EndAfter lets the playback finish before it stops.
const (
	EndAfterTrack = "track"
	EndAfterQueue = "queue"
)

const (
	fastSpeed = 2.0
	// speedHold: whoever holds the button renews the speed. A client that
	// disappears while holding must not leave the box at double speed.
	speedHold = 5 * time.Second
	// A track shorter than this that ends at once did not really play.
	stalledTrackSeconds = 1.0
)

// SetLoudness levels the volume of different recordings: "", "soft" or
// "strong". A backend without filters ignores it.
func (c *Controller) SetLoudness(mode string) error {
	backend, ok := c.backend.(interface{ SetLoudness(string) error })
	if !ok {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runBackend(func() error { return backend.SetLoudness(mode) })
}

// speedBackend is optional: a backend without it has no fast playback.
type speedBackend interface{ Speed(float64) error }

// playMode belongs to one playback session. A new selection starts in order
// and without repeat, so an audiobook is never shuffled by yesterday's music.
type playMode struct {
	// order holds queue indexes in playing order while shuffled, else nil.
	order  []int
	repeat string
	// stalled counts tracks in a row that ended without playing: a repeated
	// queue of broken files must stop instead of spinning forever.
	stalled    int
	endAfter   string
	fast       bool
	speedUntil time.Time
}

// playModesAllowed: shuffle and repeat are for music. Spoken word keeps its
// order and its position, and a live stream has no queue.
func playModesAllowed(queue []library.Track) bool {
	if len(queue) == 0 {
		return false
	}
	for _, track := range queue {
		switch track.Provider {
		case "", "local", "nas", "usb", "local-library", "nas-library", "optical", "tidal", "jellyfin":
		default:
			return false
		}
	}
	return true
}

func shuffledOrder(length, first int) []int {
	order := make([]int, 0, length)
	for i := range length {
		if i != first {
			order = append(order, i)
		}
	}
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	return append([]int{first}, order...)
}

func (c *Controller) resetPlayMode() {
	c.mode = playMode{}
	c.publishPlayMode()
}

func (c *Controller) publishPlayMode() {
	c.st.PlayModes = playModesAllowed(c.st.Queue)
	c.st.Shuffle = c.mode.order != nil
	c.st.Repeat = c.mode.repeat
	c.st.Fast = c.mode.fast
}

func (c *Controller) setShuffle(on bool) error {
	if !playModesAllowed(c.st.Queue) {
		return errors.New("shuffle is not available for this content")
	}
	c.mode.order = nil
	if on {
		c.mode.order = shuffledOrder(len(c.st.Queue), max(0, c.st.Index))
	}
	c.publishPlayMode()
	return nil
}

func (c *Controller) setRepeat(mode string) error {
	switch mode {
	case RepeatOff:
		mode = ""
	case RepeatAll, RepeatOne:
		if !playModesAllowed(c.st.Queue) {
			return errors.New("repeat is not available for this content")
		}
	default:
		return errors.New("repeat must be off, all or one")
	}
	c.mode.repeat = mode
	c.publishPlayMode()
	return nil
}

// adjacent returns the queue index one step before or after the current one
// in playing order, or -1 past either end.
func (c *Controller) adjacent(step int) int {
	position, length := c.st.Index, len(c.st.Queue)
	if c.mode.order != nil {
		position = slices.Index(c.mode.order, c.st.Index)
	}
	position += step
	if position < 0 || position >= length {
		return -1
	}
	if c.mode.order != nil {
		return c.mode.order[position]
	}
	return position
}

// following returns what plays after the current track, or -1 for the end of
// the queue. natural is false when somebody asked for the next track: that
// leaves a single repeated track.
func (c *Controller) following(natural bool) int {
	if natural && c.mode.endAfter == EndAfterTrack {
		return -1
	}
	repeat := c.mode.repeat
	if c.mode.endAfter != "" {
		repeat = ""
	}
	if natural && repeat == RepeatOne {
		return c.st.Index
	}
	if next := c.adjacent(1); next >= 0 || repeat == "" {
		return next
	}
	if c.mode.order == nil {
		return 0
	}
	// A new round gets a new order, without playing one title twice in a row.
	first := rand.IntN(len(c.st.Queue))
	if len(c.st.Queue) > 1 && first == c.st.Index {
		first = (first + 1) % len(c.st.Queue)
	}
	c.mode.order = shuffledOrder(len(c.st.Queue), first)
	return first
}

// spinning reports that a whole round of the queue ended without playing.
func (c *Controller) spinning(position, duration float64) bool {
	if position >= stalledTrackSeconds || duration >= stalledTrackSeconds {
		c.mode.stalled = 0
		return false
	}
	c.mode.stalled++
	if c.mode.repeat == "" || c.mode.stalled < len(c.st.Queue) {
		return false
	}
	log.Printf("player: repeat stopped, no title of the queue plays")
	return true
}

// EndAfter lets the given playback session finish its track or its queue and
// stop there, whatever repeat says. An empty mode takes that back. It fails if
// something else plays by now.
func (c *Controller) EndAfter(session uint64, mode string) error {
	switch mode {
	case "", EndAfterTrack, EndAfterQueue:
	default:
		return errors.New("unknown end of playback")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if session != c.st.PlaybackSession {
		return errors.New("playback session changed")
	}
	c.mode.endAfter = mode
	return nil
}

// leaveAtNextTrack keeps the place when EndAfter stopped in the middle of the
// queue: the next start continues with the title that would have followed.
func (c *Controller) leaveAtNextTrack() {
	next := c.adjacent(1)
	if next < 0 {
		return
	}
	c.st.Index = next
	c.st.Duration = 0
	// The shortest position that counts as a checkpoint; load starts such a
	// title at its beginning.
	c.st.Position = float64(minResumePositionMS) / 1000
	_ = c.saveProgressLocked(false)
	c.st.Position = 0
}

// setFast starts or ends double speed. Called with mu held.
func (c *Controller) setFast(on bool) error {
	backend, ok := c.backend.(speedBackend)
	if !on {
		if !c.mode.fast {
			return nil
		}
	} else {
		if !ok || c.st.Duration <= 0 {
			return errors.New("fast playback is not available for this content")
		}
		if c.st.State != "playing" {
			return errors.New("player is not playing")
		}
		if c.mode.fast {
			c.mode.speedUntil = time.Now().Add(speedHold)
			return nil
		}
	}
	rate := 1.0
	if on {
		rate = fastSpeed
	}
	gen := c.loadGeneration.Load()
	if err := c.runBackend(func() error {
		// Every title has its own player process, which starts at 1x.
		if c.loadGeneration.Load() != gen {
			return nil
		}
		return backend.Speed(rate)
	}); err != nil {
		return err
	}
	if c.loadGeneration.Load() != gen {
		return nil
	}
	c.mode.fast = on
	c.mode.speedUntil = time.Now().Add(speedHold)
	c.publishPlayMode()
	return nil
}
