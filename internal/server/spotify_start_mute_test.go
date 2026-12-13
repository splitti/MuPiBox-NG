package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

type busRecorder struct {
	mu     sync.Mutex
	calls  []string
	failed bool
}

func (r *busRecorder) install(m *spotifyStartMute, hold time.Duration) {
	m.hold = hold
	m.find = func(context.Context) (int, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.failed {
			return 0, errors.New("no bus")
		}
		return 42, nil
	}
	m.setMute = func(_ context.Context, _ int, mute bool) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		if mute {
			r.calls = append(r.calls, "bus-muted")
		} else {
			r.calls = append(r.calls, "bus-open")
		}
		return nil
	}
}

func (r *busRecorder) add(call string) {
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
}

func (r *busRecorder) get() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.calls, ",")
}

type recordingPlayClient struct {
	*fakeSpotifyClient
	rec *busRecorder
}

func (c recordingPlayClient) Play(context.Context, string, string) error {
	c.rec.add("play")
	return nil
}
func (c recordingPlayClient) Resume(context.Context) error {
	c.rec.add("resume")
	return nil
}
func (c recordingPlayClient) Seek(_ context.Context, position int64) error {
	c.rec.add(fmt.Sprintf("seek:%d", position))
	return nil
}

func startMuteAPI(t *testing.T, connected bool, hold time.Duration) (*API, *busRecorder) {
	t.Helper()
	rec := &busRecorder{}
	manager := &fakeSpotifyManager{client: &fakeSpotifyClient{fetchStatuses: []spotify.Status{{Connected: true}}}}
	manager.setStatus(spotify.Status{Connected: connected, Paused: connected})
	a := &API{Spotify: clientOverrideManager{fakeSpotifyManager: manager, override: recordingPlayClient{fakeSpotifyClient: manager.client, rec: rec}}}
	rec.install(&a.spotifyStartMute, hold)
	return a, rec
}

func TestSpotifyFirstPlayMutesTheBusUntilTheVolumePushIsOver(t *testing.T) {
	a, rec := startMuteAPI(t, false, 300*time.Millisecond)
	if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
		t.Fatal(err)
	}
	if got := rec.get(); got != "bus-muted,play,seek:0" {
		t.Fatalf("calls %q, want the bus muted before play", got)
	}
	time.Sleep(150 * time.Millisecond)
	if got := rec.get(); got != "bus-muted,play,seek:0" {
		t.Fatalf("bus released before the hold ended: %q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for rec.get() != "bus-muted,play,seek:0,bus-open" {
		if time.Now().After(deadline) {
			t.Fatalf("bus never released: %q", rec.get())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSpotifyAlreadyConnectedButPausedMutesTheBusBeforePlay(t *testing.T) {
	a, rec := startMuteAPI(t, true, 120*time.Millisecond)
	if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
		t.Fatal(err)
	}
	if got := rec.get(); got != "bus-muted,play,seek:0" {
		t.Fatalf("connected but paused session was not protected: %q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for rec.get() != "bus-muted,play,seek:0,bus-open" {
		if time.Now().After(deadline) {
			t.Fatalf("bus never released: %q", rec.get())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSpotifyPlayWithinAnAlreadyPlayingSessionLeavesTheBusAlone(t *testing.T) {
	a, rec := startMuteAPI(t, true, 50*time.Millisecond)
	manager := a.Spotify.(clientOverrideManager).fakeSpotifyManager
	manager.setStatus(spotify.Status{Connected: true})
	if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := rec.get(); got != "play,seek:0" {
		t.Fatalf("calls %q, want play only", got)
	}
}

func TestSpotifyStartMuteNewerStartTakesOver(t *testing.T) {
	a, rec := startMuteAPI(t, false, 200*time.Millisecond)
	first := a.beginSpotifyStartMute()
	first()
	time.Sleep(100 * time.Millisecond)
	second := a.beginSpotifyStartMute() // a second tap while the first holds
	second()
	time.Sleep(150 * time.Millisecond) // the first hold would end here
	if got := rec.get(); got != "bus-muted,bus-muted" {
		t.Fatalf("calls %q: the first release must not open the bus", got)
	}
	time.Sleep(200 * time.Millisecond)
	if got := rec.get(); got != "bus-muted,bus-muted,bus-open" {
		t.Fatalf("calls %q, want one release after the second hold", got)
	}
}

func TestSpotifyStartMuteFailureStillPlays(t *testing.T) {
	a, rec := startMuteAPI(t, false, 50*time.Millisecond)
	rec.mu.Lock()
	rec.failed = true
	rec.mu.Unlock()
	if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := rec.get(); got != "play,seek:0" {
		t.Fatalf("calls %q, want play without bus changes", got)
	}
}

// What played while the bus was muted is rewound before the bus opens:
// nothing of the first second is lost.
func TestSpotifyFirstPlayRewindsBeforeTheBusOpens(t *testing.T) {
	for _, sameTrack := range []bool{true, false} {
		a, rec := startMuteAPI(t, false, 200*time.Millisecond)
		manager := a.Spotify.(clientOverrideManager).fakeSpotifyManager
		release := a.beginSpotifyStartMute()
		playing := spotify.Status{Connected: true, Track: &spotify.Track{URI: "spotify:track:first", PositionMS: 0}}
		a.spotifyStartMute.observe(playing) // the "playing" event: where it began
		later := playing
		later.Track = &spotify.Track{URI: "spotify:track:first", PositionMS: 1100}
		if !sameTrack {
			later.Track.URI = "spotify:track:next" // skipped meanwhile
		}
		manager.setStatus(later)
		release()
		want := "bus-muted,seek:0,bus-open"
		if !sameTrack {
			want = "bus-muted,bus-open"
		}
		deadline := time.Now().Add(2 * time.Second)
		for rec.get() != want {
			if time.Now().After(deadline) {
				t.Fatalf("same track %v: calls %q, want %q", sameTrack, rec.get(), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// A connected but stopped Spotify session can still start at its old stored
// 100% level. The bus must be muted before audio, just like a paused session.
func TestSpotifyConnectedStoppedStartIsMuted(t *testing.T) {
	a, rec := startMuteAPI(t, true, 80*time.Millisecond)
	manager := a.Spotify.(clientOverrideManager).fakeSpotifyManager
	manager.setStatus(spotify.Status{Connected: true, Stopped: true})
	if err := a.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", URI: "spotify:album:x"}); err != nil {
		t.Fatal(err)
	}
	if got := rec.get(); got != "bus-muted,play,seek:0" {
		t.Fatalf("connected/stopped session was not protected: %q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for rec.get() != "bus-muted,play,seek:0,bus-open" {
		if time.Now().After(deadline) {
			t.Fatalf("bus was not released: %s", rec.get())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Spotify's playback command path (also used by older touch clients) must
// protect a paused session, not just the provider-neutral playback route.
func TestSpotifyResumeCommandMutesConnectedPausedSession(t *testing.T) {
	a, rec := startMuteAPI(t, true, 80*time.Millisecond)
	r := ttsRequest(t, a.Handler(), "POST", "/api/spotify/command", "{\"action\":\"resume\"}")
	if r.Code != 200 {
		t.Fatalf("resume request returned %d: %s", r.Code, r.Body.String())
	}
	if got := rec.get(); got != "bus-muted,resume" {
		t.Fatalf("resume became audible before protective bus mute: %s", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for rec.get() != "bus-muted,resume,bus-open" {
		if time.Now().After(deadline) {
			t.Fatalf("resume left bus muted: %s", rec.get())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSpotifyStartupRecoveryOnlyTouchesExistingBusBeforePlayback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		gen     uint64
		missing bool
		want    string
	}{
		{"existing", 0, false, "bus-open"},
		{"not-yet-created", 0, true, ""},
		{"playback-already-started", 1, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m spotifyStartMute
			r := &busRecorder{}
			r.install(&m, time.Second)
			m.gen = tc.gen
			if tc.missing {
				m.find = func(context.Context) (int, error) { return 0, errPipeWireNodeNotFound }
			}
			m.recoverExistingBus()
			if got := r.get(); got != tc.want {
				t.Fatalf("calls %q, want %q", got, tc.want)
			}
		})
	}
}
