package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// spotifyStreamGate mutes Soloist's PipeWire stream while Spotify is paused
// and whenever Spotify reports a volume above the box volume, and opens it as
// soon as Spotify plays at the box volume - at the latest
// spotifyGateMaxClosed after the stream was muted, so playback can never
// stay silent.
//
// Soloist applies its volume as PipeWire channel volumes, so a stale 100 %
// from Spotify Connect (resume after standby, a transfer from the phone, the
// first play after a boot) is audible until the box's correction arrives.
// With the gate closed at that moment it is not audible at all; at worst the
// first fraction of a second after a start is silent.
//
// Soloist creates its stream only when the first audio flows. A close
// therefore waits up to spotifyGateStreamWait for the stream to appear: on
// box .110 the first play after a Soloist start created it at 100 % 0.9 s
// after the request, and a single lookup missed it.
//
// The gate only acts on the Soloist stream (node.name "spotify"); without
// PipeWire tools or that stream (e.g. the go-librespot backend) it does
// nothing.
const (
	spotifyGateMaxClosed  = time.Second
	spotifyGateStreamWait = 5 * time.Second
)

type spotifyStreamGate struct {
	mu       sync.Mutex
	closed   bool   // desired state
	reopen   bool   // closed only until the box volume is confirmed
	muted    bool   // the current closed request has reached the stream
	gen      uint64 // bumped by every request
	running  bool
	deadline *time.Timer
	find     func(context.Context) (int, error)
	setMute  func(context.Context, int, bool) error
	wait     time.Duration // test hook for spotifyGateStreamWait
}

func (g *spotifyStreamGate) tools() (func(context.Context) (int, error), func(context.Context, int, bool) error) {
	if g.find == nil {
		g.find = findSoloistStreamNode
	}
	if g.setMute == nil {
		g.setMute = setPipeWireNodeMute
	}
	return g.find, g.setMute
}

// set requests a gate state. closed+reopen means a correction is pending:
// the gate opens again by itself spotifyGateMaxClosed after the stream was
// muted. closed without reopen (Spotify paused) keeps it closed until
// set(false, ...). PipeWire is only touched when the state changes or force
// is set (a playback start, where a freshly created stream may still be
// muted).
func (g *spotifyStreamGate) set(closed, reopen, force bool) {
	g.mu.Lock()
	changed := g.closed != closed
	g.closed, g.reopen = closed, closed && reopen
	if changed {
		g.muted = false
	}
	if !g.reopen && g.deadline != nil {
		g.deadline.Stop()
		g.deadline = nil
	}
	if g.reopen && g.muted {
		g.armDeadlineLocked()
	}
	// A close that has not reached a stream yet (Soloist created it after
	// the wait ran out) is retried with every further request.
	retry := g.closed && !g.muted
	g.mu.Unlock()
	if changed || force || retry {
		g.kick()
	}
}

func (g *spotifyStreamGate) armDeadlineLocked() {
	if g.deadline != nil {
		return
	}
	g.deadline = time.AfterFunc(spotifyGateMaxClosed, func() {
		log.Printf("spotify: opening the volume gate after %s without a confirmed box volume", spotifyGateMaxClosed)
		g.set(false, false, true)
	})
}

func (g *spotifyStreamGate) kick() {
	g.mu.Lock()
	g.gen++
	if g.running {
		g.mu.Unlock()
		return
	}
	g.running = true
	g.mu.Unlock()
	go g.run()
}

// run applies the latest desired state. The stream is looked up before
// every change: PipeWire reuses object IDs, so a remembered ID could by now
// belong to another node (in the worst case the audio bus itself).
func (g *spotifyStreamGate) run() {
	find, setMute := g.tools()
	for {
		g.mu.Lock()
		want, gen, wait := g.closed, g.gen, g.wait
		g.mu.Unlock()
		if wait <= 0 {
			wait = spotifyGateStreamWait
		}
		// Opening must reach a stream that Soloist creates only shortly
		// after its first "playing" report (and that may start muted from a
		// stored state); closing must catch a stream created after the
		// request. Both retry while nothing newer was requested.
		pause, attempts := 300*time.Millisecond, 7
		if want {
			pause = 100 * time.Millisecond
			attempts = int(wait / pause)
		}
		for attempt := 0; attempt < attempts; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			id, err := find(ctx)
			if err == nil {
				// A failed pw-cli call is retried like a missing stream;
				// otherwise a failed opening left Spotify muted until the
				// next playback start.
				if err = setMute(ctx, id, want); err != nil {
					log.Printf("spotify: volume gate (mute=%v): %v", want, err)
				}
			}
			cancel()
			if err == nil {
				g.mu.Lock()
				if want && g.gen == gen {
					g.muted = true
					if g.reopen {
						g.armDeadlineLocked()
					}
				}
				g.mu.Unlock()
			}
			if err == nil || g.superseded(gen) {
				break
			}
			time.Sleep(pause)
		}
		g.mu.Lock()
		if g.gen == gen {
			g.running = false
			g.mu.Unlock()
			return
		}
		g.mu.Unlock()
	}
}

func (g *spotifyStreamGate) superseded(gen uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gen != gen
}

func findSoloistStreamNode(ctx context.Context) (int, error) {
	return findPipeWireNode(ctx, "spotify", "Stream/Output/Audio")
}

// findAudioBusNode finds the MuPiBox audio bus every playback engine plays
// into (scripts/run-audio-bus.sh).
func findAudioBusNode(ctx context.Context) (int, error) {
	return findPipeWireNode(ctx, "mupibox_audio_bus", "Audio/Sink")
}

var errPipeWireNodeNotFound = errors.New("no PipeWire node")

func findPipeWireNode(ctx context.Context, name, class string) (int, error) {
	raw, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return 0, fmt.Errorf("pw-dump: %w", err)
	}
	var objects []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(raw, &objects); err != nil {
		return 0, err
	}
	for _, object := range objects {
		props := object.Info.Props
		if object.Type == "PipeWire:Interface:Node" && props["node.name"] == name && props["media.class"] == class {
			return object.ID, nil
		}
	}
	return 0, fmt.Errorf("%w %s", errPipeWireNodeNotFound, name)
}

func setPipeWireNodeMute(ctx context.Context, id int, mute bool) error {
	output, err := exec.CommandContext(ctx, "pw-cli", "set-param", strconv.Itoa(id), "Props",
		fmt.Sprintf("{ mute: %t }", mute)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pw-cli: %w (%s)", err, output)
	}
	return nil
}
