package server

import (
	"context"
	"testing"
	"time"
)

// The box plays local files and switches to Music Assistant. The regular status
// check can see the new title before the start command returns. From then on the
// display must not fall back to the paused local title, whose cover would flash.
func TestSwitchToMusicAssistantDoesNotFallBackToLocalTitle(t *testing.T) {
	ma := &startTransportMA{}
	api := newStartTransportAPI(t, ma)
	seen := false
	ma.duringPlay = func() {
		ma.mu.Lock()
		ma.state = "playing"
		ma.mu.Unlock()
		api.refreshSendspinActivity()
		seen = api.uiStateResponse().SendspinActive
	}
	if err := api.musicAssistantPlay(context.Background(), "library://album/1"); err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Fatal("the test did not reach the state it is about")
	}
	if !api.uiStateResponse().SendspinActive {
		t.Fatal("the display shows the paused local title again")
	}
	if now := api.nowPlaying(); now.Source != "music-assistant" {
		t.Fatalf("now playing falls back to %q", now.Source)
	}
}

// The kept status is only a bridge: the next check decides.
func TestSwitchToMusicAssistantKeepsNoStatusOfAStoppedPlayer(t *testing.T) {
	ma := &startTransportMA{}
	api := newStartTransportAPI(t, ma)
	ma.duringPlay = func() {
		ma.mu.Lock()
		ma.state = "playing"
		ma.mu.Unlock()
		api.refreshSendspinActivity()
	}
	if err := api.musicAssistantPlay(context.Background(), "library://album/1"); err != nil {
		t.Fatal(err)
	}
	ma.mu.Lock()
	ma.state = "idle"
	ma.mu.Unlock()
	api.refreshSendspinActivity()
	if api.uiStateResponse().SendspinActive {
		t.Fatal("a stopped player is still shown")
	}
}

// A single title replaces the queue of this box. Otherwise "next" goes on with
// the album that played before. Everything else keeps its own rule.
func TestSingleMusicAssistantTitleReplacesTheQueueOfThisBox(t *testing.T) {
	for name, test := range map[string]struct {
		media, start, player string
		want                 any
	}{
		"title on this box":          {"library://track/7", "", musicAssistantLocalPlayerID, "replace"},
		"title of a named service":   {"apple_music--x://track/7", "", musicAssistantLocalPlayerID, "replace"},
		"title on another speaker":   {"library://track/7", "", "kitchen", nil},
		"album from a title onwards": {"library://album/1", "library://track/7", musicAssistantLocalPlayerID, nil},
		"playlist":                   {"library://playlist/1", "", musicAssistantLocalPlayerID, nil},
	} {
		t.Run(name, func(t *testing.T) {
			ma := &startTransportMA{}
			api := newStartTransportAPI(t, ma)
			settings, _, _ := api.Store.LoadBoxSettings()
			settings.Providers.MusicAssistant.PlayerID = test.player
			if err := api.Store.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			if err := api.musicAssistantPlayFrom(context.Background(), test.media, test.start); err != nil {
				t.Fatal(err)
			}
			ma.mu.Lock()
			defer ma.mu.Unlock()
			if len(ma.starts) != 1 || ma.starts[0]["option"] != test.want {
				t.Fatalf("started with %v, want option %v", ma.starts, test.want)
			}
		})
	}
}

func TestNextOnTheLastMusicAssistantTitleChangesNothing(t *testing.T) {
	for name, test := range map[string]struct {
		index  int
		repeat string
		want   string
	}{
		"last title":     {0, "off", "playing"},
		"repeated title": {0, "all", "buffering"},
		"another left":   {-1, "off", "buffering"},
	} {
		t.Run(name, func(t *testing.T) {
			ma := &startTransportMA{}
			api := newStartTransportAPI(t, ma)
			ma.mu.Lock()
			ma.state = "playing"
			ma.queue = map[string]any{"queue_id": "box", "active": true, "items": 1 - test.index, "current_index": 0, "repeat_mode": test.repeat}
			ma.mu.Unlock()
			api.refreshSendspinActivity()
			if err := api.controlLocalMusicAssistant(context.Background(), "next"); err != nil {
				t.Fatal(err)
			}
			if state, _, active := api.sendspinPlaybackSnapshot(); !active || state != test.want {
				t.Fatalf("state %q (active %v), want %q", state, active, test.want)
			}
		})
	}
}

// startTransportStandby gives an API that plays Music Assistant and can enter standby.
func startTransportStandby(t *testing.T, ma *startTransportMA) *API {
	t.Helper()
	standbyTestAPI(t, nil) // replaces the input devices and waits
	api := newStartTransportAPI(t, ma)
	ma.mu.Lock()
	ma.state = "playing"
	ma.mu.Unlock()
	api.refreshSendspinActivity()
	if state, _, active := api.sendspinPlaybackSnapshot(); !active || state != "playing" {
		t.Fatalf("Music Assistant does not play: %q", state)
	}
	return api
}

func TestStandbyPausesMusicAssistant(t *testing.T) {
	ma := &startTransportMA{}
	api := startTransportStandby(t, ma)
	if err := api.EnterStandby("test"); err != nil {
		t.Fatal(err)
	}
	if got := ma.received(); len(got) != 1 || got[0] != "pause" {
		t.Fatalf("Music Assistant received %v, want one pause", got)
	}
	if now := api.nowPlaying(); now.State == "playing" {
		t.Fatalf("still reported as playing: %+v", now)
	}
	// Standby again, or with nothing playing: no further command.
	_ = api.EnterStandby("test")
	_ = api.ExitStandby("test")
	_ = api.EnterStandby("test")
	if got := ma.received(); len(got) != 1 {
		t.Fatalf("Music Assistant received %v", got)
	}
}

func TestStandbyDoesNotWaitForMusicAssistant(t *testing.T) {
	ma := &startTransportMA{}
	api := startTransportStandby(t, ma)
	previous := standbyMusicAssistantWait
	standbyMusicAssistantWait = 150 * time.Millisecond
	hang := make(chan struct{})
	defer func() { standbyMusicAssistantWait = previous }()
	defer close(hang)
	ma.mu.Lock()
	ma.hang = hang
	ma.mu.Unlock()
	// A status check that hangs as well holds the lock the pause needs.
	api.sendspinProbeRefreshMu.Lock()
	defer api.sendspinProbeRefreshMu.Unlock()
	start := time.Now()
	if err := api.EnterStandby("test"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 2*time.Second || !api.StandbyActive() {
		t.Fatalf("standby after %s, active %v", took, api.StandbyActive())
	}
}

func TestIdleStandbyDoesNotTouchMusicAssistant(t *testing.T) {
	ma := &startTransportMA{}
	api := startTransportStandby(t, ma)
	_ = api.enterStandbyIf("idle", func() bool { return true })
	if got := ma.received(); len(got) != 0 {
		t.Fatalf("Music Assistant received %v", got)
	}
}

// The player keeps its audio device open for 10 s after the last sound. A stop
// that Music Assistant confirms must not be reported as failed meanwhile.
func TestStopDoesNotWaitForTheAudioDevice(t *testing.T) {
	ma := &startTransportMA{}
	api := newStartTransportAPI(t, ma)
	probeSendspinPipewire = func(context.Context) (bool, error) { return true, nil }
	ma.mu.Lock()
	ma.state = "playing"
	ma.mu.Unlock()
	api.refreshSendspinActivity()
	start := time.Now()
	if err := api.controlLocalMusicAssistant(context.Background(), "stop"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("stop took %s", took)
	}
	api.refreshSendspinActivity()
	if now := api.nowPlaying(); now.Source == "music-assistant" {
		t.Errorf("still shown after the stop: %+v", now)
	}
}
