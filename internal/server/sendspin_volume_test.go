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

func TestMusicAssistantVolumeClampedAndControlledOnlyForLocalSendspin(t *testing.T) {
	var mu sync.Mutex
	current := 81
	writes := []int{}
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing MA token")
		}
		var cmd struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch cmd.Command {
		case "players/all":
			_, _ = w.Write([]byte(`[{"player_id":"local-01","name":"MuPiBox Test","available":true,"volume_level":` + itoaTest(current) + `,"device_info":{"mac_address":"02:99:00:00:00:07"}},{"player_id":"remote-speaker","name":"Speaker","available":true,"volume_level":90}]`))
		case "players/cmd/volume_set":
			if cmd.Args["player_id"] != "local-01" {
				t.Errorf("tried to change a remote speaker: %v", cmd.Args)
			}
			current = int(cmd.Args["volume_level"].(float64))
			writes = append(writes, current)
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected MA command %q", cmd.Command)
		}
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.MaxVolume = 40
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150, PlayerName: "MuPiBox Test"}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: "remote-speaker"}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:07"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken("music-assistant", "test-token"); err != nil {
		t.Fatal(err)
	}
	// Externally started MA audio was louder than the configured ceiling.
	// The monitoring pass must lower the *MA* player's volume, not mpv.
	api.refreshSendspinVolume()
	volume, known := api.sendspinVolumeSnapshot()
	if !known || volume != 40 {
		t.Fatalf("cap: volume=%d known=%v", volume, known)
	}
	if err := api.musicAssistantAdjustVolume(context.Background(), -8); err != nil {
		t.Fatal(err)
	}
	volume, known = api.sendspinVolumeSnapshot()
	if !known || volume != 32 {
		t.Fatalf("decrease: volume=%d known=%v", volume, known)
	}
	if err := api.musicAssistantAdjustVolume(context.Background(), +80); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 3 || writes[0] != 40 || writes[1] != 32 || writes[2] != 40 {
		t.Fatalf("volume cap / step mismatch: %v", writes)
	}
}
func itoaTest(n int) string { return fmt.Sprint(n) }

func TestMusicAssistantVolumeRejectsRemotePlayerAndNoStream(t *testing.T) {
	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: "http://127.0.0.1:1", PlayerID: "some-remote-speaker"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	// Protected control endpoint must never be exposed to remote clients.
	request := httptest.NewRequest(http.MethodPost, "/api/ui/music-assistant-volume", strings.NewReader(`{"volume":80}`))
	request.RemoteAddr = "192.168.1.12:1234"
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("remote touch volume accepted: %d", response.Code)
	}
}

// Sendspin v1.8.x advertises 100% after daemon (re)start. The local-only
// startup hook must apply the MuPiBox setting to the correct MA player, not a
// remotely selected output.
func TestSendspinStartupRestoresConfiguredBoxVolume(t *testing.T) {
	var mu sync.Mutex
	localVolume := 100
	remoteVolume := 91
	updates := []int{}
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var cmd struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch cmd.Command {
		case "players/all":
			_, _ = w.Write([]byte(fmt.Sprintf(
				`[{"player_id":"sendspin-local","name":"My box","available":true,"volume_level":%d,"device_info":{"mac_address":"02:99:00:00:00:02"}},{"player_id":"other","volume_level":%d,"available":true}]`,
				localVolume, remoteVolume)))
		case "players/cmd/volume_set":
			if cmd.Args["player_id"] != "sendspin-local" {
				t.Errorf("non-local player selected: %v", cmd.Args)
			}
			localVolume = int(cmd.Args["volume_level"].(float64))
			updates = append(updates, localVolume)
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected command: %s", cmd.Command)
		}
	}))
	defer ma.Close()

	api, db := externalMediaTestAPI(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.MaxVolume = 50
	settings.Audio.StartupVolume = 25
	settings.Audio.StartupVolumeRelative = true
	settings.Audio.StartupVolumePercent = 50
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PreferredCodec: "pcm", BufferMS: 150}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: "other"}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:02"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken("music-assistant", "test-token"); err != nil {
		t.Fatal(err)
	}

	volume, err := api.applySendspinStartupVolume(context.Background())
	if err != nil || volume != 25 {
		t.Fatalf("sync startup volume=%d, err=%v", volume, err)
	}
	mu.Lock()
	if localVolume != 25 || remoteVolume != 91 || len(updates) != 1 {
		t.Errorf("volume sync affected wrong player: local=%d remote=%d writes=%v", localVolume, remoteVolume, updates)
	}
	mu.Unlock()

	// Reconciliation can be invoked again without constantly resetting an
	// already-correct playback level.
	if _, err := api.applySendspinStartupVolume(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(updates) != 1 {
		t.Errorf("unnecessary repeated write: %v", updates)
	}
	mu.Unlock()
}

func TestSendspinStartupVolumeEndpointRejectsNonLoopback(t *testing.T) {
	api, _ := externalMediaTestAPI(t)
	request := httptest.NewRequest(http.MethodPost, "/api/ui/sendspin-startup-volume", strings.NewReader("{}"))
	request.RemoteAddr = "192.168.249.1:12345"
	result := httptest.NewRecorder()
	api.Handler().ServeHTTP(result, request)
	if result.Code != http.StatusForbidden {
		t.Fatalf("startup volume accepted from network: status %d", result.Code)
	}
}
