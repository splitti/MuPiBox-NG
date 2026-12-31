package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

type startControl struct {
	send func(*API) error
	want string // what Music Assistant must receive
}

func startControls(t *testing.T) map[string]startControl {
	t.Helper()
	failed := func(w *httptest.ResponseRecorder) error {
		if w.Code != http.StatusOK {
			return errors.New(w.Body.String())
		}
		return nil
	}
	command := func(action string) func(*API) error {
		return func(api *API) error {
			return failed(ttsRequest(t, api.Handler(), http.MethodPost, "/api/command", `{"action":"`+action+`"}`))
		}
	}
	homeAssistant := func(action string) func(*API) error {
		return func(api *API) error {
			r := httptest.NewRequest(http.MethodPost, "/api/ha/v1/control", strings.NewReader(`{"command":"`+action+`"}`))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.smartHomeControl(w, r)
			return failed(w)
		}
	}
	transport := func(action TransportCommand) func(*API) error {
		return func(api *API) error { return api.ExecuteTransport(context.Background(), action) }
	}
	app := func(api *API) error {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		api.handlePluginSDKPlayback(w, r, "playback.control", []byte(`{"action":"pause"}`))
		return failed(w)
	}
	return map[string]startControl{
		"button pause":            {transport(CommandPlayPause), "pause"},
		"button next":             {transport(CommandNext), "next"},
		"touch toggle":            {command("toggle"), "pause"},
		"touch next":              {command("next"), "next"},
		"touch previous":          {command("previous"), "previous"},
		"Home Assistant pause":    {homeAssistant("pause"), "pause"},
		"Home Assistant stop":     {homeAssistant("stop"), "stop"},
		"Home Assistant previous": {homeAssistant("previous"), "previous"},
		"community app pause":     {app, "pause"},
	}
}

// startTransportMA accepts a start at once, but reports the player as playing
// only after a few status reads, as a real server does.
type startTransportMA struct {
	mu         sync.Mutex
	state      string
	readsLeft  int // until "playing" is reported; below 0 means never
	accepted   bool
	refuse     bool
	duringPlay func()
	controls   []string
	// reported for the player when set
	media         map[string]any
	streamElapsed float64
	hang          chan struct{}    // the server accepts requests and does not answer
	starts        []map[string]any // arguments of play_media
	queue         map[string]any   // answer of player_queues/get
}

func (m *startTransportMA) received() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.controls)
}

func (m *startTransportMA) answer(command string, args map[string]any) (any, bool) {
	if command == "player_queues/play_media" && m.duringPlay != nil {
		m.duringPlay()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch command {
	case "players/all":
		if m.accepted && m.readsLeft > 0 {
			if m.readsLeft--; m.readsLeft == 0 {
				m.state = "playing"
			}
		}
		player := map[string]any{"player_id": "box", "name": "MuPiBox", "available": true, "volume_level": 30, "state": m.state,
			"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"}}
		if m.media != nil {
			player["current_media"], player["elapsed_time"] = m.media, m.streamElapsed
		}
		return []map[string]any{player}, true
	case "player_queues/play_media":
		m.starts = append(m.starts, args)
		m.accepted = !m.refuse
		return nil, !m.refuse
	case "player_queues/get":
		return m.queue, true
	case "player_queues/pause", "player_queues/play", "player_queues/stop", "player_queues/next", "player_queues/previous":
		action := strings.TrimPrefix(command, "player_queues/")
		m.controls = append(m.controls, action)
		m.state = map[string]string{"pause": "paused", "stop": "idle", "play": "playing", "next": "playing", "previous": "playing"}[action]
	}
	return nil, true
}

// newStartTransportAPI has a local folder playing that the new title replaces.
func newStartTransportAPI(t *testing.T, m *startTransportMA) *API {
	t.Helper()
	m.state = "idle"
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		m.mu.Lock()
		hang := m.hang
		m.mu.Unlock()
		if hang != nil {
			<-hang
			return
		}
		answer, ok := m.answer(request.Command, request.Args)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(ma.Close)
	api, db := externalMediaTestAPI(t)
	local, folder := localTestAPI(t)
	api.Player = local.Player
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID}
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
		for done := false; !done; time.Sleep(time.Millisecond) {
			api.sendspinProbeMu.Lock()
			done = !api.sendspinProbeUpdating
			api.sendspinProbeMu.Unlock()
		}
		probeSendspinPipewire = previous
	})
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	return api
}

// A command that arrives before MA reports the new title must reach that
// title. It used to reach the previous player and bring its title back.
func TestTransportCommandsReachAStartingMusicAssistantTitle(t *testing.T) {
	for name, control := range startControls(t) {
		for _, moment := range []string{"in flight", "accepted"} {
			t.Run(name+" "+moment, func(t *testing.T) {
				m := &startTransportMA{readsLeft: 2}
				api := newStartTransportAPI(t, m)
				sent := make(chan error, 1)
				if moment == "in flight" {
					m.duringPlay = func() {
						go func() { sent <- control.send(api) }()
						time.Sleep(50 * time.Millisecond) // the command is waiting by now
					}
				}
				if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
					t.Fatal(err)
				}
				if moment == "accepted" {
					sent <- control.send(api)
				}
				if err := <-sent; err != nil {
					t.Errorf("refused: %v", err)
				}
				got := m.received()
				if len(got) != 1 || got[0] != control.want {
					t.Errorf("Music Assistant received %v, want %q", got, control.want)
				}
				if state := api.Player.Status().State; state == "playing" {
					t.Error("the previous title plays again")
				}
			})
		}
	}
}

// Without a start that is under way nothing waits and nothing is redirected.
func TestTransportCommandsStayLocalWithoutAMusicAssistantStart(t *testing.T) {
	next := func(t *testing.T, api *API) {
		t.Helper()
		began := time.Now()
		if err := api.ExecuteTransport(context.Background(), CommandPlayPause); err != nil {
			t.Error(err)
		}
		if waited := time.Since(began); waited > time.Second {
			t.Errorf("waited %v", waited)
		}
	}
	t.Run("no start", func(t *testing.T) {
		m := &startTransportMA{}
		api := newStartTransportAPI(t, m)
		next(t, api)
		if state := api.Player.Status().State; state != "paused" || len(m.received()) != 0 {
			t.Fatalf("local player %q, Music Assistant received %v", state, m.received())
		}
	})
	t.Run("refused start", func(t *testing.T) {
		m := &startTransportMA{refuse: true}
		api := newStartTransportAPI(t, m)
		if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err == nil {
			t.Fatal("the refusal was not reported")
		}
		next(t, api)
		if state := api.Player.Status().State; state != "playing" || len(m.received()) != 0 {
			t.Fatalf("local player %q, Music Assistant received %v", state, m.received())
		}
	})
	t.Run("refused while the command waits", func(t *testing.T) {
		m := &startTransportMA{refuse: true}
		api := newStartTransportAPI(t, m)
		sent := make(chan error, 1)
		m.duringPlay = func() {
			go func() { sent <- api.ExecuteTransport(context.Background(), CommandPlayPause) }()
			time.Sleep(50 * time.Millisecond)
		}
		_ = api.musicAssistantPlay(context.Background(), "library://album/one")
		if err := <-sent; err != nil {
			t.Error(err)
		}
		if state := api.Player.Status().State; state != "playing" {
			t.Errorf("local player %q, want the previous title to continue", state)
		}
	})
	t.Run("local title started meanwhile", func(t *testing.T) {
		m := &startTransportMA{readsLeft: -1}
		api := newStartTransportAPI(t, m)
		if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
			t.Fatal(err)
		}
		if err := api.Player.Execute(core.Command{Action: "toggle"}); err != nil {
			t.Fatal(err)
		}
		next(t, api)
		if state := api.Player.Status().State; state != "paused" || len(m.received()) != 0 {
			t.Fatalf("local player %q, Music Assistant received %v", state, m.received())
		}
	})
}

// The screen sends "stop" on its own when it leaves the player. That clears
// the previous player and must not end the title that just started.
func TestScreenStopDoesNotEndAStartingMusicAssistantTitle(t *testing.T) {
	m := &startTransportMA{readsLeft: 2}
	api := newStartTransportAPI(t, m)
	if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/command", `{"action":"stop"}`); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := m.received(); len(got) != 0 {
		t.Fatalf("Music Assistant received %v", got)
	}
}

// If MA never reports the title, the command is refused. The previous title
// must not come back next to one that may still start.
func TestTransportCommandsAreRefusedWhileAStartStaysUnreported(t *testing.T) {
	previous := maStartCommandWait
	maStartCommandWait = 150 * time.Millisecond
	defer func() { maStartCommandWait = previous }()
	for name, control := range startControls(t) {
		t.Run(name, func(t *testing.T) {
			m := &startTransportMA{readsLeft: -1}
			api := newStartTransportAPI(t, m)
			if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
				t.Fatal(err)
			}
			if err := control.send(api); err == nil {
				t.Error("reported as done")
			}
			if state := api.Player.Status().State; state != "paused" || len(m.received()) != 0 {
				t.Errorf("local player %q, Music Assistant received %v", state, m.received())
			}
			api.maVolumeMu.Lock()
			api.maStartUntil = time.Now() // the grace period is over
			api.maVolumeMu.Unlock()
			if err := control.send(api); err != nil {
				t.Errorf("the previous player stays locked: %v", err)
			}
		})
	}
}
