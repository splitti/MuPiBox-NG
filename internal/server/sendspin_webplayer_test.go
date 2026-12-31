package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

func seedWebSendspin(api *API, playbackState string) {
	api.sendspinProbeMu.Lock()
	defer api.sendspinProbeMu.Unlock()
	api.sendspinProbeAt = time.Now()
	api.sendspinProbePlaying = true
	api.sendspinProbeMeta = map[string]any{
		"id":           "sendspin-local",
		"state":        playbackState,
		"media_title":  "Fallback title",
		"media_artist": "Fallback artist",
		"elapsed_time": float64(12.5),
		"current_media": map[string]any{
			"title":     "ZBV01_Zur Besonderen Verwendung",
			"artist":    "K.H. Scheer",
			"album":     "Perry Rhodan",
			"duration":  float64(123.5),
			"image_url": "/api/artwork/ma-cover.jpg",
		},
	}
}

func TestMusicAssistantWebPlayerStatusShowsLocalSendspin(t *testing.T) {
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.MaxVolume = 40
	settings.Services.Sendspin.Enabled = true
	settings.Providers.MusicAssistant.Enabled = true
	settings.Providers.MusicAssistant.ServerURL = "https://ma.invalid.example"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	seedWebSendspin(api, "playing")
	api.maVolumeMu.Lock()
	api.maVolumeKnown, api.maVolumeValue, api.maVolumeUpdated = true, 22, time.Now()
	api.maVolumeMu.Unlock()

	got := api.nowPlaying()
	if got.Source != "music-assistant" || got.State != "playing" || got.Title != "ZBV01_Zur Besonderen Verwendung" ||
		got.Artist != "K.H. Scheer" || got.Album != "Perry Rhodan" || got.Cover != "/api/artwork/ma-cover.jpg" ||
		got.PositionMS != 12500 || got.DurationMS != 123500 {
		t.Fatalf("local MA metadata not available: %+v", got)
	}
	rec := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/player-state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	var playback nowPlayingResponse
	var volume, maximum int
	if err := json.Unmarshal(payload["playback"], &playback); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload["volume"], &volume); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload["max_volume"], &maximum); err != nil {
		t.Fatal(err)
	}
	if playback.Source != "music-assistant" || volume != 22 || maximum != 40 {
		t.Fatalf("public browser received the wrong player state: %+v", payload)
	}
	seedWebSendspin(api, "paused")
	if paused := api.nowPlaying(); paused.State != "paused" || paused.Source != "music-assistant" {
		t.Fatalf("paused MA must remain visible: %+v", paused)
	}
	api.sendspinProbeMu.Lock()
	api.sendspinProbePlaying = false
	api.sendspinProbeMeta = nil
	api.sendspinProbeMu.Unlock()
	if stopped := api.nowPlaying(); stopped.Source != "" {
		t.Fatalf("stopped Sendspin must clear old metadata: %+v", stopped)
	}
}

func TestMusicAssistantWebPlayerCoverUsesSameOriginMAProxy(t *testing.T) {
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Providers.MusicAssistant.Enabled = true
	settings.Providers.MusicAssistant.ServerURL = "http://192.168.249.50:8095"
	settings.Services.Sendspin.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	seedWebSendspin(api, "playing")
	api.sendspinProbeMu.Lock()
	api.sendspinProbeMeta["current_media"].(map[string]any)["image_url"] = "http://192.168.249.50:8095/imageproxy/f9e023?size=512"
	api.sendspinProbeMu.Unlock()
	if cover := api.nowPlaying().Cover; cover != "/api/external/music-assistant/image/f9e023" {
		t.Fatalf("configured MA image URL should use same-origin box proxy: %q", cover)
	}
	api.sendspinProbeMu.Lock()
	api.sendspinProbeMeta["current_media"].(map[string]any)["image_url"] = "http://unknown.example/imageproxy/f9e023"
	api.sendspinProbeMu.Unlock()
	if cover := api.nowPlaying().Cover; cover != "" {
		t.Fatalf("untrusted MA image URL must not bypass URL validation: %q", cover)
	}
}

func TestMusicAssistantLocalIdentityPrefersMACOverDuplicateName(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"player_id": "different-box", "name": "MuPiBox", "available": true, "device_info": map[string]any{"mac_address": "11:22:33:44:55:66"}},
			{"player_id": "this-box", "name": "MuPiBox", "available": true, "device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}},
		})
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Services.Sendspin.Enabled = true
	settings.Services.Sendspin.PlayerName = "MuPiBox"
	settings.Providers.MusicAssistant.Enabled = true
	settings.Providers.MusicAssistant.ServerURL = ma.URL
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	players, err := api.musicAssistantPlayers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(players) != 2 || players[0]["local"] == true || players[1]["local"] != true {
		t.Fatalf("only MAC-matching physical box should be local: %+v", players)
	}
}

func TestMusicAssistantWebPlayerControlsOnlyPhysicalBoxAndSyncsVolume(t *testing.T) {
	var mu sync.Mutex
	var actions []string
	volume := 55
	remoteVolume := 90
	maState := "playing"
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var command struct {
			Command string
			Args    map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch command.Command {
		case "players/all":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"player_id": "remote-speaker", "name": "TV", "available": true, "state": "playing", "media_title": "Remote title", "volume_level": remoteVolume},
				{"player_id": "sendspin-local", "name": "MuPiBox", "available": true, "state": maState, "volume_level": volume, "device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}},
			})
		case "players/cmd/volume_set":
			if command.Args["player_id"] != "sendspin-local" {
				t.Errorf("remote speaker changed: %+v", command.Args)
			}
			volume = int(command.Args["volume_level"].(float64))
			actions = append(actions, fmt.Sprintf("volume:%d", volume))
			_, _ = w.Write([]byte("null"))
		case "player_queues/play", "player_queues/pause", "player_queues/next", "player_queues/previous":
			if command.Args["queue_id"] != "sendspin-local" {
				t.Errorf("wrong queue: %+v", command.Args)
			}
			actions = append(actions, command.Command)
			_, _ = w.Write([]byte("null"))
		case "player_queues/get": // is there a next title?
			if command.Args["queue_id"] != "sendspin-local" {
				t.Errorf("wrong queue: %+v", command.Args)
			}
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected MA command %s", command.Command)
		}
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	box, _ := localTestAPI(t)
	api.Player = box.Player
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.MaxVolume = 40
	settings.Services.Sendspin.Enabled = true
	settings.Services.Sendspin.PlayerName = "MuPiBox"
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{
		Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID,
	}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken("music-assistant", "test-token"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		state    string
		command  TransportCommand
		expected string
	}{
		{"playing", CommandPlayPause, "player_queues/pause"},
		{"paused", CommandPlayPause, "player_queues/play"},
		{"playing", CommandNext, "player_queues/next"},
		{"playing", CommandPrevious, "player_queues/previous"},
	} {
		seedWebSendspin(api, test.state)
		mu.Lock()
		maState = test.state
		mu.Unlock()
		if err := api.ExecuteTransport(context.Background(), test.command); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		last := actions[len(actions)-1]
		mu.Unlock()
		if last != test.expected {
			t.Fatalf("command %s became %s, wanted %s", test.command, last, test.expected)
		}
	}
	seedWebSendspin(api, "playing")
	rec := ttsRequest(t, api.Handler(), http.MethodPost, "/api/command", "{\"action\":\"volume\",\"value\":15}")
	if rec.Code != http.StatusOK {
		t.Fatalf("webplayer volume: %d %s", rec.Code, rec.Body.String())
	}
	if api.Player.Status().Volume != 15 {
		t.Errorf("box volume not synchronized: %d", api.Player.Status().Volume)
	}
	mu.Lock()
	if volume != 15 || remoteVolume != 90 {
		t.Errorf("volume changed incorrect target: local %d remote %d", volume, remoteVolume)
	}
	mu.Unlock()
	seedWebSendspin(api, "playing")
	rec = ttsRequest(t, api.Handler(), http.MethodPost, "/api/command", "{\"action\":\"volume_delta\",\"value\":10}")
	if rec.Code != http.StatusOK {
		t.Fatalf("relative volume: %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if volume != 25 || remoteVolume != 90 || api.Player.Status().Volume != 25 {
		t.Errorf("volume delta not synchronized")
	}
	expected := []string{"player_queues/pause", "player_queues/play", "player_queues/next", "player_queues/previous", "volume:15", "volume:25"}
	if !reflect.DeepEqual(actions, expected) {
		t.Errorf("commands = %v, want %v", actions, expected)
	}
}
