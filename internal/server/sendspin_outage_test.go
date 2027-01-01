package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/store"
)

// While Music Assistant restarts, or answers too late once, its stream still
// runs. The display keeps the title instead of a placeholder (issue 107).
func TestMusicAssistantOutageKeepsTheTitle(t *testing.T) {
	var down, missing, stopped, running atomic.Bool
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if missing.Load() {
			_, _ = w.Write([]byte("[]"))
			return
		}
		state := "playing"
		if stopped.Load() {
			state = "idle"
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"player_id": "box", "name": "MuPiBox", "available": true, "state": state, "volume_level": 30,
			"current_media": map[string]any{"uri": "library://track/1", "title": "Title", "artist": "Artist", "duration": 200, "elapsed_time": 20,
				"elapsed_time_last_updated": stamp(time.Now())},
			"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}}})
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	previousProbe, previousFrozen := probeSendspinPipewire, sendspinUnitFrozen
	probeSendspinPipewire = func(context.Context) (bool, error) { return running.Load(), nil }
	sendspinUnitFrozen = func() (bool, error) { return false, nil }
	defer func() { probeSendspinPipewire, sendspinUnitFrozen = previousProbe, previousFrozen }()

	look := func(what, title, state string) nowPlayingResponse {
		t.Helper()
		api.refreshSendspinActivity()
		got, active := api.sendspinNowPlaying()
		if active != (state != "") || got.Title != title || got.State != state {
			t.Fatalf("%s: active %v, %q %q", what, active, got.Title, got.State)
		}
		return got
	}
	running.Store(true)
	down.Store(true)
	look("never seen before", "Music Assistant", "playing")
	down.Store(false)
	before := look("playing", "Title", "playing")
	down.Store(true)
	look("first failed answer", "Title", "playing")
	if got := look("second failed answer", "Title", "playing"); got.Artist != "Artist" || got.PositionMS < before.PositionMS || got.DurationMS != 200000 {
		t.Fatalf("details lost: %+v", got)
	}
	// Silence lasts: the position stops, later the title goes.
	silentFor := func(d time.Duration) {
		api.sendspinProbeMu.Lock()
		defer api.sendspinProbeMu.Unlock()
		api.sendspinAnsweredAt = time.Now().Add(-d)
	}
	silentFor(10 * time.Second)
	frozen := look("position stops", "Title", "playing")
	time.Sleep(30 * time.Millisecond)
	if again := look("position stays", "Title", "playing"); again.PositionMS != frozen.PositionMS || again.PositionMS == 0 {
		t.Fatalf("position %d, then %d", frozen.PositionMS, again.PositionMS)
	}
	silentFor(31 * time.Second)
	look("too long without an answer", "Music Assistant", "playing")
	// The server is back, but does not know this player yet.
	down.Store(false)
	look("title again", "Title", "playing")
	missing.Store(true)
	look("player not there yet", "Title", "playing")
	missing.Store(false)
	down.Store(true)
	// The stream ends: nothing plays, whatever the title was.
	running.Store(false)
	look("stream over", "", "")
	running.Store(true)
	look("another stream", "Music Assistant", "playing")
	// An answer counts more than the memory.
	down.Store(false)
	look("back", "Title", "playing")
	stopped.Store(true)
	look("stopped", "", "")
	// A local start took over: the old title must not return.
	stopped.Store(false)
	look("again", "Title", "playing")
	api.markSendspinLocalHandoff(map[string]any{"id": "box", "current_media": map[string]any{"uri": "library://track/1"}})
	down.Store(true)
	api.refreshSendspinActivity()
	if got, _ := api.sendspinNowPlaying(); got.Title == "Title" {
		t.Fatal("the title of the old session came back")
	}
}

// The next title appears soon after the end of the last one (issue 178).
func TestMusicAssistantLooksMoreOftenAtTheEndOfATitle(t *testing.T) {
	now := time.Now()
	title := func(state string, position, duration float64) map[string]any {
		return map[string]any{"state": state, "elapsed_time": position, "media_duration": duration, "position_at": now}
	}
	api := &API{}
	age := func(after time.Duration) time.Duration { return api.sendspinProbeMaxAge(now.Add(after)) }
	want := func(what string, got, want time.Duration) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	want("nothing plays", age(0), sendspinProbeCacheDuration)
	api.sendspinProbePlaying, api.sendspinProbeMeta = true, title("playing", 198, 200)
	want("before the end", age(time.Second), sendspinProbeCacheDuration)
	want("at the end", age(2*time.Second), sendspinTitleEndProbe)
	want("still at the end", age(11*time.Second), sendspinTitleEndProbe)
	want("the length was wrong", age(12*time.Second), sendspinProbeCacheDuration)
	api.sendspinProbeMeta = title("playing", 0, 180)
	want("next title", age(0), sendspinProbeCacheDuration)
	want("its end", age(180*time.Second), sendspinTitleEndProbe)
	api.sendspinProbeMeta = title("paused", 200, 200)
	want("paused at the end", age(0), sendspinProbeCacheDuration)
	api.sendspinProbeMeta = title("playing", 50, 0)
	want("radio", age(time.Hour), sendspinProbeCacheDuration)
}
