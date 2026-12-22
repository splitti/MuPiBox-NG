package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"mupibox/internal/store"
)

// A stored title whose music service was set up again needs a second start
// under the current address. Volume commands belong to the box's player for
// the whole time, not only until the first attempt is refused.
func TestVolumeFollowsMusicAssistantDuringASecondStart(t *testing.T) {
	var mu sync.Mutex
	volume, starts := 55, []string{}
	var api *API
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		mu.Lock()
		defer mu.Unlock()
		var answer any
		switch request.Command {
		case "players/all":
			answer = []map[string]any{{"player_id": "box", "name": "MuPiBox", "available": true, "volume_level": volume, "state": "idle",
				"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}}}
		case "players/cmd/volume_set":
			volume = int(request.Args["volume_level"].(float64))
		case "providers":
			answer = []map[string]any{{"instance_id": "spotify--new", "domain": "spotify", "type": "music", "available": true, "is_streaming_provider": true}}
		case "music/item_by_uri":
			if request.Args["uri"] != "spotify--new://album/1" {
				http.Error(w, "gone", http.StatusInternalServerError)
				return
			}
			answer = map[string]any{"uri": "spotify--new://album/1", "name": "Title"}
		case "player_queues/play_media":
			media, _ := request.Args["media"].(string)
			starts = append(starts, media)
			mu.Unlock()
			follows := api.volumeFollowsMusicAssistant()
			mu.Lock()
			if !follows {
				t.Errorf("start %d (%s): volume commands go to the local player", len(starts), media)
			}
			if media != "spotify--new://album/1" {
				http.Error(w, "gone", http.StatusInternalServerError)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	local, _ := localTestAPI(t)
	api.Player = local.Player
	settings, _, _ := db.LoadBoxSettings()
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	previous := probeSendspinPipewire
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	defer func() {
		for done := false; !done; {
			api.sendspinProbeMu.Lock()
			done = !api.sendspinProbeUpdating
			api.sendspinProbeMu.Unlock()
		}
		probeSendspinPipewire = previous
	}()
	if err := api.musicAssistantPlay(context.Background(), "spotify--old://album/1"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := len(starts)
	mu.Unlock()
	if got != 2 {
		t.Errorf("started %d times, want the refused and the current address", got)
	}
	if !api.volumeFollowsMusicAssistant() {
		t.Error("the accepted second start is not followed")
	}
}
