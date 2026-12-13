package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestSendspinReconnectPreservesCurrentBoxVolume(t *testing.T) {
	var mu sync.Mutex
	actual := 100
	writes := []int{}
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Command string
			Args    map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "bad", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch req.Command {
		case "players/all":
			fmt.Fprintf(w, `[{"player_id":"local-test","name":"MuPiBox","available":true,"volume_level":%d,"device_info":{"mac_address":"02:00:00:00:00:01"}}]`, actual)
		case "players/cmd/volume_set":
			if req.Args["player_id"] != "local-test" {
				t.Error("wrong target")
			}
			actual = int(req.Args["volume_level"].(float64))
			writes = append(writes, actual)
			fmt.Fprint(w, "null")
		default:
			t.Errorf("unexpected command %s", req.Command)
			http.Error(w, "unexpected", 400)
		}
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	s, _, _ := db.LoadBoxSettings()
	s.Audio.StartupVolume = 30
	s.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
	s.WiFi.PrimaryMAC = "02:00:00:00:00:01"
	s.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
	if err := db.SaveBoxSettings(s); err != nil {
		t.Fatal(err)
	}
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api.Player = player
	for _, want := range []int{0, 17} {
		if err := player.Execute(core.Command{Action: "volume", Value: float64(want)}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		actual = 100
		mu.Unlock()
		got, err := api.applySendspinStartupVolume(context.Background())
		if err != nil || got != want {
			t.Fatalf("reconnect volume=%d want=%d err=%v", got, want, err)
		}
		mu.Lock()
		if actual != want {
			t.Errorf("MA readback=%d want=%d", actual, want)
		}
		mu.Unlock()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || writes[0] != 0 || writes[1] != 17 {
		t.Fatalf("unexpected volume changes %v", writes)
	}
}
