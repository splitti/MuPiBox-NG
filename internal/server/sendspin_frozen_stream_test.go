package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

// Standby freezes the Sendspin service. PipeWire keeps the output stream of a
// frozen player in the running state, although nothing can play. Without a
// player state from Music Assistant that stream alone made the box report
// "playing" for the whole standby and kept idle shutdown away (issue 135).
func TestFrozenSendspinStreamIsNotPlayback(t *testing.T) {
	for _, test := range []struct {
		name        string
		state       string
		unreachable bool
		missing     bool
		frozen      bool
		frozenErr   bool
		active      bool
		idleBlocked bool
	}{
		{name: "player missing, frozen", missing: true, frozen: true},
		{name: "server unreachable, frozen", unreachable: true, frozen: true},
		{name: "player missing, not frozen", missing: true, active: true, idleBlocked: true},
		{name: "server unreachable, not frozen", unreachable: true, active: true, idleBlocked: true},
		{name: "player missing, freezer state unreadable", missing: true, frozenErr: true, active: true, idleBlocked: true},
		// Music Assistant stays authoritative for its own states.
		{name: "playing, frozen", state: "playing", frozen: true, active: true, idleBlocked: true},
		{name: "paused, frozen", state: "paused", frozen: true, active: true},
		{name: "stopped, frozen", state: "stopped", frozen: true},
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
			previousProbe, previousFrozen := probeSendspinPipewire, sendspinUnitFrozen
			probeSendspinPipewire = func(context.Context) (bool, error) { return true, nil }
			sendspinUnitFrozen = func() (bool, error) {
				if test.frozenErr {
					return false, errors.New("no cgroup")
				}
				return test.frozen, nil
			}
			defer func() { probeSendspinPipewire, sendspinUnitFrozen = previousProbe, previousFrozen }()
			if active := api.sendspinSessionActive(true); active != test.active {
				t.Errorf("session active = %v, want %v", active, test.active)
			}
			if blocked := api.idleAudioActive(false); blocked != test.idleBlocked {
				t.Errorf("idle power blocked = %v, want %v", blocked, test.idleBlocked)
			}
			if uncertain := api.sendspinActivityUncertain(); uncertain {
				t.Error("a readable stream state must not count as an uncertain probe")
			}
		})
	}
}

func TestSendspinUnitFrozenReadsTheCgroupState(t *testing.T) {
	dir := t.TempDir()
	previous := sendspinUnitCgroupEvents
	defer func() { sendspinUnitCgroupEvents = previous }()
	for _, test := range []struct {
		name    string
		content string
		frozen  bool
		fails   bool
	}{
		{name: "frozen", content: "populated 1\nfrozen 1\n", frozen: true},
		{name: "running", content: "populated 1\nfrozen 0\n"},
		{name: "no freezer line", content: "populated 1\n", fails: true},
		{name: "missing file", fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			sendspinUnitCgroupEvents = filepath.Join(dir, test.name)
			if test.content != "" {
				if err := os.WriteFile(sendspinUnitCgroupEvents, []byte(test.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			frozen, err := sendspinUnitFrozen()
			if (err != nil) != test.fails || frozen != test.frozen {
				t.Fatalf("frozen = %v, err = %v; want frozen %v, error %v", frozen, err, test.frozen, test.fails)
			}
		})
	}
}
