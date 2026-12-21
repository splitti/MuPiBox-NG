package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"mupibox/internal/store"
)

// Reading the audio graph starts pw-dump. An idle box must not do that every
// two seconds, but every state in which the graph decides still needs it.
func TestAudioGraphIsReadOnlyWhenItCanChangeTheResult(t *testing.T) {
	for _, test := range []struct {
		name        string
		state       string
		unreachable bool
		missing     bool
		paused      bool
		streaming   bool
		reads       int32
		active      bool
	}{
		{name: "idle", state: "idle"},
		{name: "stopped", state: "stopped"},
		{name: "off", state: "off"},
		// Music Assistant is right about a stop: the stream may still drain.
		{name: "idle while the stream drains", state: "idle", streaming: true},
		{name: "playing", state: "playing", reads: 1, active: true},
		{name: "playing with stream", state: "playing", streaming: true, reads: 1, active: true},
		{name: "paused", state: "paused", reads: 1, active: true},
		{name: "unknown state with stream", state: "something", streaming: true, reads: 1, active: true},
		{name: "idle after a pause on the box", state: "idle", paused: true, reads: 1, active: true},
		{name: "server unreachable, silent", unreachable: true, reads: 1},
		{name: "server unreachable, stream running", unreachable: true, streaming: true, reads: 1, active: true},
		{name: "player missing, stream running", missing: true, streaming: true, reads: 1, active: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Command string `json:"command"`
				}
				_ = json.NewDecoder(r.Body).Decode(&payload)
				var answer any
				switch payload.Command {
				case "players/all":
					players := []map[string]any{}
					if !test.missing {
						players = append(players, map[string]any{"player_id": "box", "name": "MuPiBox", "available": true,
							"state": test.state, "media_title": "Title", "volume_level": 30,
							"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}})
					}
					answer = players
				case "player_queues/get":
					answer = map[string]any{"ended": false, "current_item": map[string]any{"queue_item_id": "1"}}
				}
				_ = json.NewEncoder(w).Encode(answer)
			}))
			defer ma.Close()
			api, db := externalMediaTestAPI(t)
			settings, _, _ := db.LoadBoxSettings()
			url := ma.URL
			if test.unreachable {
				url = "http://127.0.0.1:1"
			}
			settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: url, PlayerID: musicAssistantLocalPlayerID}
			settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
			settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
			if err := db.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			var reads atomic.Int32
			previous := probeSendspinPipewire
			probeSendspinPipewire = func(context.Context) (bool, error) {
				reads.Add(1)
				return test.streaming, nil
			}
			defer func() { probeSendspinPipewire = previous }()
			if test.paused {
				api.noteSendspinPause(map[string]any{"id": "box", "state": "paused", "media_title": "Title"})
			}
			if active := api.sendspinSessionActive(true); active != test.active {
				t.Errorf("session active = %v, want %v", active, test.active)
			}
			if got := reads.Load(); got != test.reads {
				t.Errorf("audio graph read %d times, want %d", got, test.reads)
			}
		})
	}
}
