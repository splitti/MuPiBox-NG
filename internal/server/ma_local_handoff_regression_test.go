package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mupibox/internal/store"
)

func TestMALocalReplacementAndMuteReadback(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		muted, applyVolume, wantPlay bool
	}{
		{"replace-running-queue", false, true, true},
		{"confirmed-zero", true, true, true},
		{"ignored-zero", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			volume, plays, pauses := 30, 0, 0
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
					fmt.Fprintf(w, `[{"player_id":"local-test","name":"MuPiBox","available":true,"state":"playing","volume_level":%d,"device_info":{"mac_address":"02:00:00:00:00:01"}}]`, volume)
				case "players/cmd/volume_set":
					if tc.applyVolume {
						volume = int(req.Args["volume_level"].(float64))
					}
					fmt.Fprint(w, "null")
				case "player_queues/pause":
					pauses++
					http.Error(w, "unnecessary same-queue pause", 503)
				case "player_queues/dont_stop_the_music":
					if req.Args["queue_id"] != "local-test" || req.Args["dont_stop_the_music_enabled"] != false {
						t.Errorf("unexpected autoplay change: %#v", req.Args)
					}
					fmt.Fprint(w, "null")
				case "player_queues/play_media":
					plays++
					if tc.muted && volume != 0 {
						t.Error("play without confirmed zero")
					}
					fmt.Fprint(w, "null")
				default:
					t.Errorf("unexpected command %s", req.Command)
					http.Error(w, "unexpected", 400)
				}
			}))
			defer ma.Close()
			api, db := externalMediaTestAPI(t)
			s, _, _ := db.LoadBoxSettings()
			s.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
			s.WiFi.PrimaryMAC = "02:00:00:00:00:01"
			s.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
			if tc.muted {
				s.Audio.StartupVolumeRelative = true
				s.Audio.StartupVolumePercent = 0
			}
			if err := db.SaveBoxSettings(s); err != nil {
				t.Fatal(err)
			}
			if tc.muted && api.currentBoxVolume() != 0 {
				t.Fatal("zero-volume fixture not configured")
			}
			err := api.musicAssistantPlay(context.Background(), "library://track/synthetic")
			mu.Lock()
			defer mu.Unlock()
			if pauses != 0 {
				t.Errorf("same queue unnecessarily paused: %d", pauses)
			}
			if tc.wantPlay {
				if err != nil || plays != 1 {
					t.Fatalf("expected play, calls=%d err=%v", plays, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "did not confirm zero") || plays != 0 {
				t.Fatalf("unconfirmed mute must prevent play, calls=%d err=%v", plays, err)
			}
		})
	}
}
