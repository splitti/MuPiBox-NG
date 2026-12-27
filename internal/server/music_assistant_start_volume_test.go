package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

// startVolumeMA imitates a Music Assistant server whose player keeps
// reporting "idle" after an accepted start, as the real one does for a while.
type startVolumeMA struct {
	mu        sync.Mutex
	volume    int
	state     string
	written   []int
	duringRun func() // runs while play_media is in flight
	onRead    func() // runs after a volume was read, before the answer is used
	fail      bool
	onWrite   func() // runs before a volume is applied
	// refuseVolume answers volume changes with an error.
	refuseVolume bool
}

func (m *startVolumeMA) level() int { m.mu.Lock(); defer m.mu.Unlock(); return m.volume }

func newStartVolumeAPI(t *testing.T, m *startVolumeMA, playerID string) *API {
	t.Helper()
	m.state = "idle"
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch request.Command {
		case "players/all":
			m.mu.Lock()
			answer, hook := []map[string]any{
				{"player_id": "box-sendspin", "name": "MuPiBox local", "available": true, "volume_level": m.volume, "state": m.state,
					"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}},
				{"player_id": "remote", "name": "Remote", "available": true, "volume_level": 70, "state": "idle"},
			}, m.onRead
			m.onRead = nil
			m.mu.Unlock()
			if hook != nil {
				hook()
			}
			_ = json.NewEncoder(w).Encode(answer)
		case "players/cmd/volume_set":
			if request.Args["player_id"] != "box-sendspin" {
				t.Errorf("changed another speaker: %v", request.Args)
			}
			if m.onWrite != nil {
				m.onWrite()
			}
			if m.refuseVolume {
				http.Error(w, "no", http.StatusInternalServerError)
				return
			}
			m.mu.Lock()
			m.volume = int(request.Args["volume_level"].(float64))
			m.written = append(m.written, m.volume)
			m.mu.Unlock()
			_, _ = w.Write([]byte("null"))
		case "player_queues/play_media":
			if m.duringRun != nil {
				m.duringRun()
			}
			if m.fail {
				http.Error(w, "no", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte("null"))
		case "player_queues/dont_stop_the_music":
			// Switching autoplay off on the queue changes nothing for the volume.
			_, _ = w.Write([]byte("null"))
		case "music/item_by_uri", "providers":
			// Looking up why a title was refused changes nothing.
			if !m.fail {
				t.Errorf("looked up a title that plays: %q", request.Command)
			}
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected command %q", request.Command)
		}
	}))
	t.Cleanup(ma.Close)
	api, db := externalMediaTestAPI(t)
	local, _ := localTestAPI(t)
	api.Player = local.Player
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: playerID}
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken("music-assistant", "test-token"); err != nil {
		t.Fatal(err)
	}
	previous := probeSendspinPipewire
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	t.Cleanup(func() {
		// Reading the current source starts a probe in the background.
		for busy := true; busy; time.Sleep(time.Millisecond) {
			api.sendspinProbeMu.Lock()
			busy = api.sendspinProbeUpdating
			api.sendspinProbeMu.Unlock()
		}
		probeSendspinPipewire = previous
	})
	setBoxVolume(t, api, 30)
	return api
}

func setBoxVolume(t *testing.T, api *API, volume int) {
	t.Helper()
	if err := api.switchOutputPlaybackLevel("local", volume); err != nil {
		t.Error(err)
	}
}

// Every control must reach the new title, whether the command arrives while
// MA still prepares it or before MA reports the player as active.
func TestVolumeCommandsReachAStartingMusicAssistantTitle(t *testing.T) {
	controls := map[string]struct {
		send func(*testing.T, *API)
		want int
	}{
		"touch and web": {func(t *testing.T, api *API) {
			if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/command", `{"action":"volume","value":12}`); w.Code != http.StatusOK {
				t.Errorf("status %d: %s", w.Code, w.Body)
			}
		}, 12},
		"button": {func(t *testing.T, api *API) {
			if err := api.ExecuteTransport(context.Background(), CommandVolumeDown); err != nil {
				t.Error(err)
			}
		}, -1},
		"Home Assistant": {func(t *testing.T, api *API) {
			r := httptest.NewRequest(http.MethodPost, "/api/ha/v1/control", strings.NewReader(`{"command":"set_volume","value":20}`))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.smartHomeControl(w, r)
			if w.Code != http.StatusOK {
				t.Errorf("status %d: %s", w.Code, w.Body)
			}
		}, 12},
	}
	for name, control := range controls {
		for _, moment := range []string{"in flight", "accepted"} {
			t.Run(name+" "+moment, func(t *testing.T) {
				m := &startVolumeMA{volume: 55}
				api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
				want := control.want
				if want < 0 {
					want = 30 - api.transportVolumeStep()
				}
				if moment == "in flight" {
					m.duringRun = func() { control.send(t, api) }
				}
				if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
					t.Fatal(err)
				}
				if moment == "accepted" {
					control.send(t, api)
				}
				if got, box := m.level(), api.currentBoxVolume(); got != want || box != want {
					t.Fatalf("title plays at %d, box shows %d, want %d (writes %v)", got, box, want, m.written)
				}
			})
		}
	}
}

// An output switch changes only the box volume. The title must not keep the
// louder level it was started with.
func TestMusicAssistantStartFollowsABoxVolumeChangedMeanwhile(t *testing.T) {
	m := &startVolumeMA{volume: 55}
	api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
	m.duringRun = func() { setBoxVolume(t, api, 10) }
	if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
		t.Fatal(err)
	}
	if m.level() != 10 || len(m.written) != 2 {
		t.Fatalf("volume %d, writes %v", m.level(), m.written)
	}
}

func TestMusicAssistantStartWithoutChangeSetsTheVolumeOnce(t *testing.T) {
	m := &startVolumeMA{volume: 55}
	api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
	if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
		t.Fatal(err)
	}
	if len(m.written) != 1 || m.level() != 30 {
		t.Fatalf("writes %v", m.written)
	}
}

// Two quick presses must both count.
func TestParallelMusicAssistantVolumeStepsAreNotLost(t *testing.T) {
	m := &startVolumeMA{volume: 30}
	api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := api.musicAssistantAdjustVolume(context.Background(), -2); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if m.level() != 14 || api.currentBoxVolume() != 14 {
		t.Fatalf("volume %d, box %d, want 14", m.level(), api.currentBoxVolume())
	}
}

// The ceiling check reads 81 %, then the user selects 15 %. Writing the
// ceiling afterwards would be a sudden jump to 60 %.
func TestMusicAssistantCeilingDoesNotOverrideAQuieterCommand(t *testing.T) {
	m := &startVolumeMA{volume: 81}
	api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
	m.mu.Lock() // the fake server may already be answering
	m.onRead = func() {
		if _, err := api.setSendspinBoxVolume(context.Background(), 15, false); err != nil {
			t.Error(err)
		}
	}
	m.mu.Unlock()
	api.refreshSendspinVolume()
	if m.level() != 15 {
		t.Fatalf("volume %d, writes %v", m.level(), m.written)
	}
}

func TestVolumeStaysLocalWithoutALocalMusicAssistantStart(t *testing.T) {
	t.Run("another speaker", func(t *testing.T) {
		m := &startVolumeMA{volume: 55}
		api := newStartVolumeAPI(t, m, "remote")
		if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
			t.Fatal(err)
		}
		if api.volumeFollowsMusicAssistant() {
			t.Fatal("a remote start took over the box volume")
		}
	})
	t.Run("failed start", func(t *testing.T) {
		m := &startVolumeMA{volume: 55, fail: true}
		api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
		if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err == nil {
			t.Fatal("start did not fail")
		}
		if api.volumeFollowsMusicAssistant() {
			t.Fatal("a failed start keeps the volume")
		}
	})
	t.Run("expired or replaced", func(t *testing.T) {
		m := &startVolumeMA{volume: 55}
		api := newStartVolumeAPI(t, m, musicAssistantLocalPlayerID)
		if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
			t.Fatal(err)
		}
		if !api.volumeFollowsMusicAssistant() {
			t.Fatal("accepted start is not followed")
		}
		local, folder := localTestAPI(t)
		api.Player = local.Player
		if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
			t.Fatal(err)
		}
		if api.volumeFollowsMusicAssistant() {
			t.Fatal("a playing local title lost its volume control")
		}
		if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
			t.Fatal(err)
		}
		api.maVolumeMu.Lock()
		api.maStartUntil = time.Now().Add(-time.Second)
		api.maVolumeMu.Unlock()
		if api.volumeFollowsMusicAssistant() {
			t.Fatal("the start is followed forever")
		}
	})
}

// A hanging server must not queue up commands that are applied much later.
func TestMusicAssistantVolumeTurnEndsWithItsContext(t *testing.T) {
	api := &API{}
	done, err := api.takeMusicAssistantVolumeTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := api.takeMusicAssistantVolumeTurn(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second turn: %v", err)
	}
	done()
	if done, err = api.takeMusicAssistantVolumeTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	done()
}
