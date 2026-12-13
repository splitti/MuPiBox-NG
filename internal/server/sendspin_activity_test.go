package server

import (
	"context"
	"encoding/json"
	"fmt"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// A Sendspin implementation may render under a generic ALSA/PipeWire node.
// The actual Music Assistant player's state remains authoritative.
func TestMAExternallyStartedAudioPreventsIdlePowerAndPausesOnLocalStart(t *testing.T) {
	var mu sync.Mutex
	state := "playing"
	pauseCount := 0
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch payload.Command {
		case "players/all":
			_, _ = w.Write([]byte(fmt.Sprintf(`[{"player_id":"sendspin-local","name":"MuPiBox local","available":true,"state":"%s","media_title":"External title","media_artist":"Artist","volume_level":35,"device_info":{"mac_address":"02:99:00:00:00:06"}}]`, state)))
		case "player_queues/pause":
			if payload.Args["queue_id"] != "sendspin-local" {
				t.Errorf("wrong local MA player selected: %#v", payload.Args)
			}
			pauseCount++
			state = "paused"
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected MA call: %s", payload.Command)
		}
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
	previousProbe := probeSendspinPipewire
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	defer func() { probeSendspinPipewire = previousProbe }()
	if !api.sendspinSessionActive(true) {
		t.Fatal("remote playing must block idle shutdown without a Sendspin-named PipeWire node")
	}
	ui := api.uiStateResponse()
	if !ui.SendspinActive || !ui.Playing || ui.SendspinTitle != "External title" || ui.SendspinArtist != "Artist" {
		t.Fatalf("UI state missing MA media: %#v", ui)
	}
	if err := api.pauseSpotifyIfPlaying("folder"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if pauseCount != 1 || state != "paused" {
		t.Fatalf("local playback did not pause MA: calls=%d state=%s", pauseCount, state)
	}
}

func TestPipewireDetectsExternalSendspinOnlyWhileStreaming(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"external playing", `[{"type":"PipeWire:Interface:Node","info":{"state":"running","props":{"media.class":"Stream/Output/Audio","application.process.binary":"sendspin-player"}}}]`, true},
		{"paused", `[{"type":"PipeWire:Interface:Node","info":{"state":"suspended","props":{"media.class":"Stream/Output/Audio","application.name":"sendspin-player"}}}]`, false},
		{"reported ALSA stream", `[{"type":"PipeWire:Interface:Node","info":{"state":"running","props":{"media.class":"Stream/Output/Audio","node.name":"alsa_playback.sendspin-player"}}}]`, true},
		{"other audio", `[{"type":"PipeWire:Interface:Node","info":{"state":"running","props":{"media.class":"Stream/Output/Audio","application.name":"mpv"}}}]`, false},
		{"daemon not playing", `[{"type":"PipeWire:Interface:Client","info":{"state":"running","props":{"application.name":"sendspin-player"}}}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pipewireSendspinStreamRunning([]byte(tc.data))
			if err != nil || got != tc.want {
				t.Fatalf("%v, %v want %v", got, err, tc.want)
			}
		})
	}
}

func TestExternalSendspinBlocksIdlePowerStages(t *testing.T) {
	a, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Providers.MusicAssistant.Enabled = true
		s.Providers.MusicAssistant.ServerURL = "https://ma.example.invalid"
		s.Services.Sendspin.Enabled = true
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "shutdown"}}
	})
	old := probeSendspinPipewire
	t.Cleanup(func() { probeSendspinPipewire = old })
	calls := 0
	probeSendspinPipewire = func(_ context.Context) (bool, error) { calls++; return true, nil }
	if !a.sendspinSessionActive(true) || !a.uiStateResponse().Playing {
		t.Fatal("remote Sendspin playback must be reported to QML as active")
	}
	if err := a.IdlePower("shutdown"); err != errIdlePowerPlaying {
		t.Fatalf("external audio shutdown guard: %v", err)
	}
	if calls < 2 {
		t.Fatalf("must recheck immediately before shutdown, probes=%d", calls)
	}
	probeSendspinPipewire = func(_ context.Context) (bool, error) { return false, nil }
	a.sendspinSessionActive(true)
	if a.idleAudioSessionActive() {
		t.Fatal("stopped Sendspin player must not prevent idle power")
	}
}

func TestPausedSendspinRetainsOwnershipButAllowsIdlePower(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"player_id":"sendspin-local","name":"MuPiBox local","available":true,"state":"paused","media_title":"Paused title","device_info":{"mac_address":"02:98:00:00:00:06"}}]`))
	}))
	defer ma.Close()
	a, _ := standbyTestAPI(t, func(s *store.BoxSettings) {
		s.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
		s.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
		s.WiFi.PrimaryMAC = "02:98:00:00:00:06"
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "shutdown"}}
	})
	old := probeSendspinPipewire
	defer func() { probeSendspinPipewire = old }()
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	if !a.sendspinSessionActive(true) {
		t.Fatal("pause must keep Sendspin session identity")
	}
	ui := a.uiStateResponse()
	if ui.Playing || !ui.SendspinActive || ui.SendspinState != "paused" {
		t.Fatalf("paused metadata must remain but idle policy must be inactive: %#v", ui)
	}
	if err := a.IdlePower("shutdown"); err == nil || err.Error() != "system agent unavailable" {
		t.Fatalf("confirmed pause must allow idle power: %v", err)
	}
	// Even an MA pause report is not enough if the local audio graph is
	// still running. Fresh power guard must reject conflicting evidence.
	probeSendspinPipewire = func(context.Context) (bool, error) { return true, nil }
	if err := a.IdlePower("shutdown"); err != errIdlePowerPlaying {
		t.Fatalf("running stream must block shutdown despite reported pause: %v", err)
	}
}
