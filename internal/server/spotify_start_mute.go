package server

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"mupibox/internal/providers/spotify"
)

// A Spotify start from idle (a fresh or already-connected but paused/stopped
// session) may get Spotify's stored volume pushed to the device
// 0.14-0.27 s after playback started: 100 % on box .110, corrected to the
// box volume 20-40 ms later. Recorded at the sink, that reached the speaker
// in 1 of 3 starts (about 30 dB above the box volume). Soloist creates its
// stream only when audio starts, too late to mute that stream, so the box
// mutes its own audio bus around such a start and releases it once the
// push is over. What played meanwhile is rewound first: the box seeks back
// to where playback began (the position of the first "playing" event), so
// nothing is missed. Starts within a running session are not touched.
const (
	spotifyStartBusHold = 1200 * time.Millisecond
	// spotifyStartSeekSettle lets Soloist refill its buffer after the
	// rewind before the bus opens.
	spotifyStartSeekSettle = 150 * time.Millisecond
)

type spotifyStartMute struct {
	mu      sync.Mutex
	gen     uint64
	timer   *time.Timer
	find    func(context.Context) (int, error)
	setMute func(context.Context, int, bool) error
	hold    time.Duration // test hook for spotifyStartBusHold
	// active: the bus is held for the current start; the first "playing"
	// status during it is where to rewind to.
	active   bool
	started  bool
	startURI string
	startPos int64
}

func (m *spotifyStartMute) tools() (func(context.Context) (int, error), func(context.Context, int, bool) error, time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.find == nil {
		m.find = findAudioBusNode
	}
	if m.setMute == nil {
		m.setMute = setPipeWireNodeMute
	}
	hold := m.hold
	if hold <= 0 {
		hold = spotifyStartBusHold
	}
	return m.find, m.setMute, hold
}

// beginSpotifyStartMute mutes the audio bus before the box itself starts
// Spotify from an idle state, whether the session is disconnected or already
// connected but paused/stopped, and returns the function that releases it
// spotifyStartBusHold after the play request finished.
func (a *API) beginSpotifyStartMute() func() {
	if a == nil || a.Spotify == nil || a.Spotify.Status().Playing() {
		return func() {}
	}
	m := &a.spotifyStartMute
	find, setMute, hold := m.tools()
	m.mu.Lock()
	m.gen++
	gen := m.gen
	m.started = false
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	id, err := find(ctx)
	if err == nil {
		err = setMute(ctx, id, true)
	}
	if err != nil {
		log.Printf("spotify: muting the audio bus for the first play: %v", err)
		return func() {}
	}
	m.mu.Lock()
	if m.gen == gen {
		m.active = true
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.gen == gen {
			m.timer = time.AfterFunc(hold, func() { a.finishSpotifyStartMute(gen) })
		}
	}
}

// observe remembers where playback began during a hold (Spotify events).
func (m *spotifyStartMute) observe(status spotify.Status) {
	if !status.Playing() || status.Track == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active && !m.started {
		m.started, m.startURI, m.startPos = true, status.Track.URI, status.Track.PositionMS
	}
}

// finishSpotifyStartMute rewinds to where playback began, still muted, and
// opens the bus unless a newer start took over.
func (a *API) finishSpotifyStartMute(gen uint64) {
	m := &a.spotifyStartMute
	m.mu.Lock()
	current, started, uri, pos := m.gen == gen, m.started, m.startURI, m.startPos
	m.mu.Unlock()
	if !current {
		return
	}
	if started && a.Spotify != nil && a.spotifyUseAllowed() {
		if status := a.Spotify.Status(); status.Track != nil && status.Track.URI == uri {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := a.Spotify.Client().Seek(ctx, pos); err != nil {
				log.Printf("spotify: rewinding the muted first play: %v", err)
			} else {
				time.Sleep(spotifyStartSeekSettle)
			}
			cancel()
		}
	}
	m.mu.Lock()
	current = m.gen == gen
	if current {
		m.active = false
	}
	m.mu.Unlock()
	if current {
		m.unmute()
	}
}

// recoverExistingBus restores a sink left muted by a previous backend process.
// A not-yet-created sink is initialized unmuted by run-audio-bus.sh.
func (m *spotifyStartMute) recoverExistingBus() {
	find, setMute, _ := m.tools()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gen != 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	id, err := find(ctx)
	if err != nil {
		if !errors.Is(err, errPipeWireNodeNotFound) {
			log.Printf("spotify: checking audio bus after backend start: %v", err)
		}
		return
	}
	if err := setMute(ctx, id, false); err != nil {
		log.Printf("spotify: recovering audio bus after backend start: %v", err)
	}
}

// unmute opens the bus, retried briefly: a bus left muted silences the box.
func (m *spotifyStartMute) unmute() { m.unmuteAttempts(5) }

func (m *spotifyStartMute) unmuteAttempts(attempts int) {
	find, setMute, _ := m.tools()
	for attempt := 0; attempt < attempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		id, err := find(ctx)
		if err == nil {
			err = setMute(ctx, id, false)
		}
		cancel()
		if err == nil {
			return
		}
		log.Printf("spotify: releasing the audio bus: %v", err)
		if attempt+1 < attempts {
			time.Sleep(300 * time.Millisecond)
		}
	}
}
