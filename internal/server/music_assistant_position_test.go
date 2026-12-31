package server

import (
	"math"
	"testing"
	"time"
)

func maPlayer(uri string, elapsed, updated any, duration float64) map[string]any {
	media := map[string]any{"uri": uri, "duration": duration}
	if elapsed != nil {
		media["elapsed_time"] = elapsed
	}
	if updated != nil {
		media["elapsed_time_last_updated"] = updated
	}
	return map[string]any{"id": "box", "state": "playing", "current_media": media}
}

func stamp(at time.Time) float64 { return float64(at.UnixNano()) / 1e9 }

func wantPosition(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s: position %.2f, want %.2f", what, got, want)
	}
}

// What the reporter saw: Music Assistant says "0 s" once, at the start of the
// title, and the player counts the whole stream of the album.
func TestMusicAssistantPositionRunsBetweenAnchors(t *testing.T) {
	start := time.Now()
	player := maPlayer("library://track/1", 0.0, stamp(start), 200)
	player["elapsed_time"], player["elapsed_time_last_updated"] = 4711.0, stamp(start)
	var clock maPositionClock
	for second := 1; second <= 210; second += 2 {
		got, ok := clock.read(player, true, start.Add(time.Duration(second)*time.Second))
		if !ok {
			t.Fatal("no position")
		}
		wantPosition(t, "running title", got, math.Min(float64(second), 200))
	}
	// The next title starts at a real 0, not at the count of the stream.
	next := start.Add(212 * time.Second)
	player["current_media"] = maPlayer("library://track/2", 0.0, stamp(next), 180)["current_media"]
	got, _ := clock.read(player, true, next.Add(time.Second))
	wantPosition(t, "next title", got, 1)
}

func TestMusicAssistantPositionKeepsPauseAndResume(t *testing.T) {
	start := time.Now()
	player := maPlayer("library://track/1", 10.0, stamp(start), 200)
	var clock maPositionClock
	read := func(playing bool, second int) float64 {
		got, _ := clock.read(player, playing, start.Add(time.Duration(second)*time.Second))
		return got
	}
	wantPosition(t, "playing", read(true, 2), 12)
	// The anchor is not renewed: the position reached stays.
	wantPosition(t, "pause", read(false, 4), 14)
	wantPosition(t, "still paused", read(false, 9), 14)
	wantPosition(t, "resumed", read(true, 11), 14)
	wantPosition(t, "goes on", read(true, 13), 16)
	// Seeking renews it.
	player["current_media"] = maPlayer("library://track/1", 100.0, stamp(start.Add(14*time.Second)), 200)["current_media"]
	wantPosition(t, "seek", read(true, 15), 101)
}

func TestMusicAssistantPositionWithWrongOrMissingTime(t *testing.T) {
	now := time.Now()
	for name, test := range map[string]struct {
		player map[string]any
		want   float64
	}{
		"server clock ahead":       {maPlayer("library://track/1", 5.0, stamp(now.Add(time.Hour)), 200), 5},
		"server clock far behind":  {maPlayer("library://track/1", 5.0, stamp(now.Add(-time.Hour)), 200), 5},
		"no time":                  {maPlayer("library://track/1", 5.0, nil, 200), 5},
		"only the player's value":  {map[string]any{"id": "box", "elapsed_time": 7.0, "elapsed_time_last_updated": stamp(now.Add(-2 * time.Second)), "media_duration": 60.0}, 9},
		"radio without a duration": {maPlayer("library://radio/1", 0.0, stamp(now.Add(-time.Hour)), 0), 3600},
	} {
		var clock maPositionClock
		got, ok := clock.read(test.player, true, now)
		if !ok {
			t.Fatalf("%s: no position", name)
		}
		wantPosition(t, name, got, test.want)
	}
	// A server clock 30 s behind is noticed when the title changes between
	// two looks, and the title does not jump afterwards.
	var clock maPositionClock
	clock.read(maPlayer("library://track/1", 0.0, stamp(now.Add(-90*time.Second)), 200), true, now)
	second := maPlayer("library://track/2", 0.0, stamp(now.Add(-29*time.Second)), 200)
	got, _ := clock.read(second, true, now.Add(2*time.Second))
	wantPosition(t, "clock behind", got, 0)
	got, _ = clock.read(second, true, now.Add(4*time.Second))
	wantPosition(t, "clock behind, later", got, 2)
	if _, ok := clock.read(map[string]any{"id": "box"}, true, now); ok {
		t.Error("a position without any report")
	}
}

func TestSendspinTimingFollowsACachedTitle(t *testing.T) {
	read := time.Now()
	player := maPlayer("library://track/1", 0.0, stamp(read), 60)
	player["elapsed_time"], player["position_at"] = 10.0, read
	position, duration := sendspinTiming(player, read.Add(1500*time.Millisecond))
	wantPosition(t, "cached title", position, 11.5)
	if duration != 60 {
		t.Errorf("duration %v", duration)
	}
	position, _ = sendspinTiming(player, read.Add(5*time.Minute))
	wantPosition(t, "end of the title", position, 60)
	player["state"] = "paused"
	position, _ = sendspinTiming(player, read.Add(30*time.Second))
	wantPosition(t, "paused", position, 10)
}

// From the answer of the server to the two interfaces that show the position.
func TestMusicAssistantPositionReachesDisplayAndAPI(t *testing.T) {
	ma := &startTransportMA{state: "playing"}
	api := newStartTransportAPI(t, ma)
	started := time.Now().Add(-42 * time.Second)
	ma.mu.Lock()
	ma.state = "playing"
	ma.media = map[string]any{"uri": "library://track/1", "title": "Title", "duration": 200.0,
		"elapsed_time": 0.0, "elapsed_time_last_updated": stamp(started)}
	ma.streamElapsed = 5000
	ma.mu.Unlock()
	api.refreshSendspinActivity()
	if got := api.nowPlaying(); got.PositionMS < 41000 || got.PositionMS > 50000 || got.DurationMS != 200000 {
		t.Errorf("now playing: %d of %d ms", got.PositionMS, got.DurationMS)
	}
	if got := api.uiStateResponse(); got.SendspinPosition < 41 || got.SendspinPosition > 50 {
		t.Errorf("display: %.1f s", got.SendspinPosition)
	}
}
