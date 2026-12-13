package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

// Real trace from box .10: 15 % at activation, a 100 % reset ~0.5 s later,
// then the 60 % maximum an earlier implementation clamped to.
func TestSpotifyFollowsBoxVolumeAtActivation(t *testing.T) {
	var h spotifyVolumeHandoff
	start := time.Unix(500, 0)
	if d := h.evaluate(start, "playback_state", true, true, 15, 15, 60); d.volume != 15 || d.enforce || d.adopt {
		t.Fatalf("matching start: %+v", d)
	}
	for _, incoming := range []int{100, 60, 20, 5} {
		d := h.evaluate(start.Add(500*time.Millisecond), "volume_changed", true, true, incoming, 15, 60)
		if d.volume != 15 || !d.enforce || d.adopt {
			t.Fatalf("report %d right after start must be replaced by the box volume: %+v", incoming, d)
		}
	}
}

// The reported incident: a session paused by standby stays "active"; on
// wake the phone resumes it and Spotify reports 100. That resume is a new
// transition, so the box volume wins again.
func TestSpotifyResumeAfterStandbyTakesBoxVolumeNotMaximum(t *testing.T) {
	var h spotifyVolumeHandoff
	t0 := time.Unix(1000, 0)
	_ = h.evaluate(t0, "playback_state", true, true, 30, 30, 60)
	_ = h.evaluate(t0.Add(time.Minute), "playback_changed", true, false, 30, 30, 60) // standby pauses
	wake := t0.Add(8 * time.Hour)
	d := h.evaluate(wake, "playback_changed", true, true, 100, 30, 60)
	if d.volume != 30 || !d.enforce || d.adopt {
		t.Fatalf("resumed session must play at the box volume 30: %+v", d)
	}
	if d := h.evaluate(wake.Add(9*time.Second), "volume_changed", true, true, 100, 30, 60); d.volume != 30 || !d.enforce {
		t.Fatalf("late reset inside the window: %+v", d)
	}
}

func TestSpotifyAppChangesAfterTheWindowAreLimited(t *testing.T) {
	var h spotifyVolumeHandoff
	t0 := time.Unix(2000, 0)
	_ = h.evaluate(t0, "playback_state", true, true, 30, 30, 60)
	steady := t0.Add(time.Minute)
	if d := h.evaluate(steady, "volume_changed", true, true, 12, 30, 60); d.volume != 12 || !d.adopt || d.enforce {
		t.Fatalf("lowering from the app must be accepted: %+v", d)
	}
	if d := h.evaluate(steady, "volume_changed", true, true, 38, 30, 60); d.volume != 38 || !d.adopt || d.enforce {
		t.Fatalf("small raise from the app: %+v", d)
	}
	if d := h.evaluate(steady, "volume_changed", true, true, 100, 30, 60); d.volume != 40 || !d.adopt || !d.enforce {
		t.Fatalf("a single 30->100 report must become at most 40: %+v", d)
	}
	if d := h.evaluate(steady, "volume_changed", true, true, 65, 58, 60); d.volume != 60 || !d.enforce {
		t.Fatalf("never above the configured maximum: %+v", d)
	}
	for _, event := range []string{"device_changed", "auth_state"} {
		if d := h.evaluate(steady.Add(time.Minute), event, true, true, 90, 30, 60); d.volume != 30 || !d.enforce {
			t.Fatalf("%s must re-arm the box volume: %+v", event, d)
		}
	}
}

func TestSpotifyEchoOfLocalCommandsIsAcceptedFully(t *testing.T) {
	var h spotifyVolumeHandoff
	t0 := time.Unix(3000, 0)
	_ = h.evaluate(t0, "playback_state", true, true, 20, 20, 60)
	h.noteLocalVolume(60) // box UI: straight to the maximum while armed
	if d := h.evaluate(time.Now(), "volume_changed", true, true, 60, 20, 60); d.volume != 60 || !d.adopt || d.enforce {
		t.Fatalf("the box's own change must not be limited: %+v", d)
	}
}

func TestSpotifyInactiveSessionNeverMovesTheBox(t *testing.T) {
	var h spotifyVolumeHandoff
	if d := h.evaluate(time.Unix(4000, 0), "auth_state", false, false, 100, 25, 60); d.volume != 25 || d.adopt || d.enforce {
		t.Fatalf("an inactive session must not change anything: %+v", d)
	}
}

func TestSpotifyVolumeStatusUsesAcceptedBoxVolumeInsteadOfConnect100(t *testing.T) {
	player := testPlayer(t)
	if err := player.Execute(core.Command{Action: "volume", Value: 15}); err != nil {
		t.Fatal(err)
	}
	a := &API{Player: player}
	response := a.spotifyStatusResponse(spotify.Status{Connected: true, Volume: 100, VolumeSteps: 100})
	if response.Volume != 15 || response.VolumeSteps != 100 {
		t.Fatalf("UI exposed unexpected incoming Connect volume: %+v", response)
	}
}

// Integration through the real event callback: the 100 % report is answered
// with the box volume and never reaches the core volume.
func TestSpotifyVolumeArbitrationRestoresBoxVolume(t *testing.T) {
	writes := make(chan int, 8)
	client := &fakeSpotifyClient{volumeWrites: writes}
	manager := &fakeSpotifyManager{client: client}
	a, player := newArbitrationTestAPI(t, manager)
	if err := player.Execute(core.Command{Action: "volume", Value: 15}); err != nil {
		t.Fatal(err)
	}
	a.WireSpotifyArbitration()
	status := spotify.Status{Connected: true, Stopped: false, Volume: 15, PlayOrigin: "mupibox"}
	manager.deliver("playback_state", status)
	status.Volume = 100
	manager.deliver("volume_changed", status)
	select {
	case got := <-writes:
		if got != 15 {
			t.Fatalf("restoration must use the box volume 15: %d", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no Spotify volume restoration was requested")
	}
	if got := player.Status().Volume; got != 15 {
		t.Fatalf("box jumped to %d, want 15", got)
	}
	// After the transition window an ordinary app change still works.
	a.spotifyVolumeHandoff.mu.Lock()
	a.spotifyVolumeHandoff.armedUntil = time.Time{}
	a.spotifyVolumeHandoff.mu.Unlock()
	status.Volume = 24
	manager.deliver("volume_changed", status)
	if got := player.Status().Volume; got != 24 {
		t.Fatalf("app volume change lost: %d", got)
	}
}

func TestSpotifyVolumeEnforcerCoalescesAndKeepsTheLatestTarget(t *testing.T) {
	var mu sync.Mutex
	var sent []int
	release := make(chan struct{})
	e := &spotifyVolumeEnforcer{send: func(_ context.Context, v int) error {
		mu.Lock()
		sent = append(sent, v)
		first := len(sent) == 1
		mu.Unlock()
		if first {
			<-release // the first command is slow
		}
		return nil
	}}
	e.request(10)
	time.Sleep(20 * time.Millisecond)
	for _, v := range []int{11, 12, 13} {
		e.request(v)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(sent) >= 2 && sent[len(sent)-1] == 13
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 || sent[0] != 10 || sent[1] != 13 {
		t.Fatalf("want [10 13] (intermediate targets coalesced), got %v", sent)
	}
}
