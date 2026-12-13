package server

import (
	"context"
	"log"
	"sync"
	"time"
)

// The box volume is the single source of truth; Spotify follows it.
//
// Spotify Connect pushes volumes the box did not ask for: Soloist's persisted
// value, the controller's last value after a transfer, or a 100 % reset after
// the box woke from standby with a paused (still "active") session. Earlier
// guards only distrusted large jumps right after the first activation, so a
// resumed session could still move the box to its maximum. The rules now:
//
//   - On every transition (playback starts or resumes, device change,
//     re-authentication, session becomes active) Spotify is armed for
//     spotifyVolumeArmWindow: during that time it takes the box volume in
//     both directions; the box value is pushed to Soloist.
//   - Afterwards app changes still work, within limits: lowering is always
//     accepted, raising by at most spotifyVolumeMaxStep points per report
//     and never above the configured maximum. A single 30 -> 100 report
//     becomes 40; a smooth drag in the app arrives in small steps anyway.
//   - The box's own commands (UI, buttons, Home Assistant) are announced via
//     noteLocalVolume and their echo is accepted unchanged.
const (
	spotifyVolumeArmWindow  = 10 * time.Second
	spotifyVolumeMaxStep    = 10
	spotifyLocalEchoTimeout = 3 * time.Second
)

type spotifyVolumeHandoff struct {
	mu          sync.Mutex
	wasActive   bool
	wasPlaying  bool
	armedUntil  time.Time
	localTarget int
	localAt     time.Time
}

type spotifyVolumeDecision struct {
	volume     int  // the box volume after this report
	adopt      bool // the box takes volume (an accepted app change)
	enforce    bool // Soloist must be set to volume
	armed      bool // a transition window is open (for logging)
	transition bool // this report started or resumed the session
}

func clampPercent(v, maximum int) int {
	if v < 0 {
		return 0
	}
	if v > maximum {
		return maximum
	}
	return v
}

// evaluate is deterministic so ordering edge cases can be tested without
// sleeps. box is the current box volume, maximum the configured ceiling.
func (h *spotifyVolumeHandoff) evaluate(now time.Time, eventType string, active, playing bool, incoming, box, maximum int) spotifyVolumeDecision {
	h.mu.Lock()
	defer h.mu.Unlock()
	if maximum <= 0 || maximum > 100 {
		maximum = 100
	}
	box = clampPercent(box, maximum)
	incoming = clampPercent(incoming, 100)
	if !active {
		h.wasActive, h.wasPlaying = false, false
		return spotifyVolumeDecision{volume: box}
	}
	transition := !h.wasActive || (playing && !h.wasPlaying) ||
		eventType == "device_changed" || eventType == "auth_state"
	h.wasActive, h.wasPlaying = true, playing
	if transition {
		h.armedUntil = now.Add(spotifyVolumeArmWindow)
	}
	armed := now.Before(h.armedUntil)
	result := func(d spotifyVolumeDecision) spotifyVolumeDecision {
		d.transition = transition
		return d
	}
	if !h.localAt.IsZero() && now.Sub(h.localAt) < spotifyLocalEchoTimeout && incoming == h.localTarget {
		// Echo of the box's own command: the box already decided this value.
		v := clampPercent(incoming, maximum)
		return result(spotifyVolumeDecision{volume: v, adopt: v != box, enforce: v != incoming, armed: armed})
	}
	switch {
	case incoming == box:
		return result(spotifyVolumeDecision{volume: box, armed: armed})
	case armed:
		return result(spotifyVolumeDecision{volume: box, enforce: true, armed: true})
	case incoming < box:
		return result(spotifyVolumeDecision{volume: incoming, adopt: true})
	default:
		v := incoming
		if v > box+spotifyVolumeMaxStep {
			v = box + spotifyVolumeMaxStep
		}
		v = clampPercent(v, maximum)
		return result(spotifyVolumeDecision{volume: v, adopt: v != box, enforce: v != incoming})
	}
}

// noteLocalVolume announces a volume the box itself is about to send to
// Spotify (UI, buttons, Home Assistant), so its echo is not limited.
func (h *spotifyVolumeHandoff) noteLocalVolume(target int) {
	h.mu.Lock()
	h.localTarget, h.localAt = target, time.Now()
	h.mu.Unlock()
}

// spotifyVolumeEnforcer pushes the box volume to Soloist from one goroutine.
// Requests coalesce: only the latest target is sent, none is lost, and a
// burst of stale Connect reports never queues up commands.
type spotifyVolumeEnforcer struct {
	mu      sync.Mutex
	target  int
	running bool
	send    func(context.Context, int) error
}

func (e *spotifyVolumeEnforcer) request(target int) {
	e.mu.Lock()
	e.target = target
	if e.running || e.send == nil {
		e.mu.Unlock()
		return
	}
	e.running = true
	e.mu.Unlock()
	go e.run()
}

func (e *spotifyVolumeEnforcer) run() {
	for {
		e.mu.Lock()
		target := e.target
		e.mu.Unlock()
		var err error
		for attempt := 0; attempt < 2; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err = e.send(ctx, target)
			cancel()
			if err == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if err != nil {
			log.Printf("spotify: setting box volume %d on Spotify failed: %v", target, err)
		}
		e.mu.Lock()
		if e.target == target {
			e.running = false
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()
	}
}
