package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

type gateRecorder struct {
	gate    *spotifyStreamGate
	mu      sync.Mutex
	nextID  int
	calls   []string // "id:mute"
	noNode  bool
	failSet int // number of setMute calls that fail before succeeding
}

func (r *gateRecorder) install(g *spotifyStreamGate) {
	r.gate = g
	g.find = func(context.Context) (int, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.noNode {
			return 0, errors.New("no stream")
		}
		r.nextID++ // a fresh lookup every time, never a remembered ID
		return r.nextID, nil
	}
	g.setMute = func(_ context.Context, id int, mute bool) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		state := "open"
		if mute {
			state = "closed"
		}
		if r.failSet > 0 {
			r.failSet--
			r.calls = append(r.calls, state+"-failed")
			return errors.New("pw-cli: transient failure")
		}
		r.calls = append(r.calls, state)
		_ = id
		return nil
	}
}

// waitFor waits until the complete call sequence equals want and the gate has
// taken note of the last call. The recorder sees a call before the gate does; a
// request in between would mute the stream a second time (harmless, but the
// tests count the calls).
func (r *gateRecorder) waitFor(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		got := strings.Join(r.calls, ",")
		r.mu.Unlock()
		r.gate.mu.Lock()
		idle := !r.gate.running
		r.gate.mu.Unlock()
		if idle && got == strings.Join(want, ",") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("gate calls [%s], want [%s] (idle=%v)", got, strings.Join(want, ","), idle)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *gateRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func TestSpotifyGateClosesWhilePausedAndOpensAtTheBoxVolume(t *testing.T) {
	var rec gateRecorder
	a := &API{}
	rec.install(&a.spotifyStreamGate)
	paused := spotify.Status{Connected: true, Paused: true, Volume: 30}
	a.updateSpotifyVolumeGate("playback_changed", true, paused, spotifyVolumeDecision{volume: 30})
	rec.waitFor(t, "closed")
	// Resume after standby with a stale 100 %: stays closed for the correction.
	playing := spotify.Status{Connected: true, Volume: 100}
	a.updateSpotifyVolumeGate("playback_changed", true, playing, spotifyVolumeDecision{volume: 30, enforce: true, transition: true})
	time.Sleep(50 * time.Millisecond)
	if got := rec.count(); got != 1 {
		t.Fatalf("the gate must stay closed while Spotify is louder than the box (%d calls)", got)
	}
	// Soloist confirms the box volume: open.
	playing.Volume = 30
	a.updateSpotifyVolumeGate("volume_changed", true, playing, spotifyVolumeDecision{volume: 30})
	rec.waitFor(t, "closed", "open")
	// Periodic snapshots and repeated equal states do not touch PipeWire.
	before := rec.count()
	a.updateSpotifyVolumeGate("position_sync", true, playing, spotifyVolumeDecision{volume: 30})
	a.updateSpotifyVolumeGate("volume_changed", true, playing, spotifyVolumeDecision{volume: 30})
	time.Sleep(50 * time.Millisecond)
	if rec.count() != before {
		t.Fatalf("redundant gate changes: %d -> %d", before, rec.count())
	}
	// A new playback start always re-opens (a fresh stream may start muted).
	a.updateSpotifyVolumeGate("playback_state", true, playing, spotifyVolumeDecision{volume: 30, transition: true})
	rec.waitFor(t, "closed", "open", "open")
}

func TestSpotifyGateNeverStaysClosedLongerThanOneSecond(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	rec.install(&g)
	g.set(true, true, false) // correction pending, but Soloist never confirms
	rec.waitFor(t, "closed")
	time.Sleep(spotifyGateMaxClosed + 300*time.Millisecond)
	rec.waitFor(t, "closed", "open")
}

func TestSpotifyGateRetriesOpeningUntilTheStreamExists(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	rec.install(&g)
	rec.mu.Lock()
	rec.noNode = true
	rec.mu.Unlock()
	g.set(true, false, false)
	g.set(false, false, true)
	time.Sleep(400 * time.Millisecond)
	rec.mu.Lock()
	rec.noNode = false // Soloist created its stream shortly after "playing"
	rec.mu.Unlock()
	rec.waitFor(t, "open")
}

func TestSpotifyGateRetriesWhenOpeningTheStreamFails(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	rec.install(&g)
	g.set(true, false, false)
	rec.waitFor(t, "closed")
	rec.mu.Lock()
	rec.failSet = 1
	rec.mu.Unlock()
	g.set(false, false, false)
	rec.waitFor(t, "closed", "open-failed", "open")
}

// Soloist creates its stream only when audio flows; the first play after a
// boot created it 0.9 s after the request, at 100 %. A close must catch it.
func TestSpotifyGateCloseWaitsForALateStream(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	rec.install(&g)
	rec.mu.Lock()
	rec.noNode = true
	rec.mu.Unlock()
	g.set(true, false, true)
	time.Sleep(400 * time.Millisecond)
	rec.mu.Lock()
	rec.noNode = false
	rec.mu.Unlock()
	rec.waitFor(t, "closed")
}

// The one-second guarantee counts from the moment the stream is muted: a
// deadline running from the request opened the gate before the stream
// even existed, i.e. while Spotify still played at its stale volume.
func TestSpotifyGateDeadlineStartsWhenTheStreamIsMuted(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	rec.install(&g)
	rec.mu.Lock()
	rec.noNode = true
	rec.mu.Unlock()
	g.set(true, true, true)
	time.Sleep(spotifyGateMaxClosed + 200*time.Millisecond)
	if rec.count() != 0 {
		t.Fatalf("gate acted before the stream existed: %d calls", rec.count())
	}
	rec.mu.Lock()
	rec.noNode = false
	rec.mu.Unlock()
	rec.waitFor(t, "closed")
	time.Sleep(spotifyGateMaxClosed / 2)
	if rec.count() != 1 {
		t.Fatal("gate reopened less than spotifyGateMaxClosed after muting")
	}
	rec.waitFor(t, "closed", "open")
}

type gateCheckingClient struct {
	*fakeSpotifyClient
	gate         *spotifyStreamGate
	closedAtPlay bool
}

func (c *gateCheckingClient) Play(context.Context, string, string) error {
	c.gate.mu.Lock()
	c.closedAtPlay = c.gate.closed
	c.gate.mu.Unlock()
	return nil
}

type clientOverrideManager struct {
	*fakeSpotifyManager
	override spotify.PlaybackClient
}

func (m clientOverrideManager) Client() spotify.PlaybackClient { return m.override }

// A start by the box itself holds the gate closed before Spotify becomes
// audible; switching albums while Spotify already plays does not.
func TestSpotifyStartByTheBoxClosesTheGateFirst(t *testing.T) {
	for _, playing := range []bool{false, true} {
		var rec gateRecorder
		a := &API{}
		rec.install(&a.spotifyStreamGate)
		manager := &fakeSpotifyManager{client: &fakeSpotifyClient{fetchStatuses: []spotify.Status{{Connected: true}}}}
		manager.setStatus(spotify.Status{Connected: true, Paused: !playing, Volume: 30})
		client := &gateCheckingClient{fakeSpotifyClient: manager.client, gate: &a.spotifyStreamGate}
		a.Spotify = clientOverrideManager{fakeSpotifyManager: manager, override: client}
		if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
			t.Fatal(err)
		}
		if client.closedAtPlay == playing {
			t.Fatalf("playing=%v: gate closed at Play = %v", playing, client.closedAtPlay)
		}
		if !playing {
			rec.waitFor(t, "closed")
		}
	}
}

// A stream that appears after the close wait ran out is still muted by the
// next request (e.g. Spotify reporting its stale volume).
func TestSpotifyGateRetriesAnUnappliedCloseOnTheNextRequest(t *testing.T) {
	var rec gateRecorder
	var g spotifyStreamGate
	g.wait = 200 * time.Millisecond
	rec.install(&g)
	rec.mu.Lock()
	rec.noNode = true
	rec.mu.Unlock()
	g.set(true, true, true)
	time.Sleep(400 * time.Millisecond) // the wait is over, nothing was muted
	rec.mu.Lock()
	rec.noNode = false
	rec.mu.Unlock()
	g.set(true, true, false) // no state change, but not muted yet
	rec.waitFor(t, "closed")
}
