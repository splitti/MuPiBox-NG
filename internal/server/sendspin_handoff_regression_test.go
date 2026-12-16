package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

// issue #152: MA can retain the old title after Sendspin has stopped.
// Reproduce the API/media handoff against a local mock, never a real MA server.
func newSendspinHandoffTestAPI(t *testing.T, initial string, beforeControl ...func(string)) (*API, string, func(string, string)) {
	t.Helper()
	var mu sync.Mutex
	state, title := initial, "Chapter 7: Circus"
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode MA command: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(beforeControl) > 0 && (request.Command == "player_queues/pause" || request.Command == "player_queues/stop") {
			beforeControl[0](request.Command)
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch request.Command {
		case "players/all":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"player_id": "box-sendspin", "name": "MuPiBox local", "available": true,
					"device_info": map[string]any{"mac_address": "02:99:00:00:00:06"},
					"state":       state, "media_title": title, "elapsed_time": 0.0,
					"current_media": map[string]any{"uri": "ma://chapter/" + title, "title": title}},
			})
		case "player_queues/get":
			_ = json.NewEncoder(w).Encode(map[string]any{"current_item": map[string]any{"name": title}, "ended": false})
		case "player_queues/play":
			state = "playing"
			_, _ = w.Write([]byte("null"))
		case "player_queues/next", "player_queues/previous":
			state = "stopped"
			_, _ = w.Write([]byte("null"))
		case "player_queues/stop":
			state = "stopped"
			_, _ = w.Write([]byte("null"))
		case "player_queues/pause":
			if request.Args["queue_id"] != "box-sendspin" {
				t.Errorf("pause routed to wrong MA player: %v", request.Args)
			}
			state = "paused"
			_, _ = w.Write([]byte("null"))
		default:
			t.Errorf("unexpected MA command %q", request.Command)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(ma.Close)
	api, db := externalMediaTestAPI(t)
	local, folderID := localTestAPI(t)
	api.Player = local.Player
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{
		Enabled: true, ServerURL: ma.URL, PlayerID: musicAssistantLocalPlayerID,
	}
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	previousProbe := probeSendspinPipewire
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	t.Cleanup(func() { probeSendspinPipewire = previousProbe })
	return api, folderID, func(nextState, nextTitle string) {
		mu.Lock()
		defer mu.Unlock()
		state, title = nextState, nextTitle
	}
}

func TestMAStalePlayingDoesNotReappearAfterNASStopOrPause(t *testing.T) {
	api, folderID, setMA := newSendspinHandoffTestAPI(t, "playing")
	if !api.sendspinSessionActive(true) || api.nowPlaying().Source != "music-assistant" {
		t.Fatal("MA must be visible before the local handoff")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
		t.Fatal(err)
	}
	if got := api.nowPlaying(); got.Source != "local" || got.State != "playing" {
		t.Fatalf("NAS started: %+v", got)
	}
	// Simulate a stale MA snapshot after the real Sendspin stream stopped.
	// It misleadingly says 'playing' but has no audible PipeWire stream and
	// the same media/position as the session that yielded to NAS.
	setMA("playing", "Chapter 7: Circus")
	if active := api.sendspinSessionActive(true); active {
		t.Fatal("stale MA 'playing' must not revive the old Sendspin session")
	}
	if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if got := api.nowPlaying(); got.Source != "local" || got.State != "paused" {
		t.Fatalf("NAS pause should retain the NAS metadata: %+v", got)
	}
	if err := api.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if got := api.nowPlaying(); got.Source != "" || got.State != "stopped" {
		t.Fatalf("NAS stop must go idle, not resurrect MA: %+v", got)
	}
	if api.parentalPlaybackActive() {
		t.Fatal("stale MA metadata must not count as active listening time")
	}
	rec := ttsRequest(t, api.Handler(), http.MethodGet, "/api/now-playing", "")
	var webState nowPlayingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &webState); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || webState.Source != "" || webState.State != "stopped" {
		t.Fatalf("wrong public now-playing snapshot: %d %s", rec.Code, rec.Body.String())
	}
	// The physical transport must resume NAS rather than get stuck trying
	// to control the falsely reported MA player.
	if err := api.ExecuteTransport(context.Background(), CommandPlayPause); err != nil {
		t.Fatalf("resume local track after NAS stop: %v", err)
	}
	if got := api.nowPlaying(); got.Source != "local" || got.State != "playing" {
		t.Fatalf("local resume routed to wrong source: %+v", got)
	}
	if err := api.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	// A new external track really is a new session and must be recognized.
	setMA("playing", "Chapter 8: New session")
	if !api.sendspinSessionActive(true) {
		t.Fatal("new MA track should reactivate Sendspin after the local handoff")
	}
	if got := api.nowPlaying(); got.Source != "music-assistant" || got.Title != "Chapter 8: New session" {
		t.Fatalf("new externally started MA track not restored: %+v", got)
	}
}

func TestMARetainedMetadataWithoutTransportStateIsIdle(t *testing.T) {
	api, _, _ := newSendspinHandoffTestAPI(t, "")
	state, _, err := api.musicAssistantLocalPlayback(context.Background())
	if err != nil || state != "idle" {
		t.Fatalf("metadata-only MA player must be idle: state=%q err=%v", state, err)
	}
	if api.sendspinSessionActive(true) || api.nowPlaying().Source != "" {
		t.Fatal("stopped Sendspin must not be marked playing just from media_title")
	}
}

func TestMAHandoffGenerationRejectsLateProbe(t *testing.T) {
	api, folderID, _ := newSendspinHandoffTestAPI(t, "playing")
	started := make(chan struct{})
	release := make(chan struct{})
	probeSendspinPipewire = func(context.Context) (bool, error) {
		close(started)
		<-release
		return false, nil
	}
	finished := make(chan struct{})
	go func() {
		api.sendspinSessionActive(true)
		close(finished)
	}()
	<-started
	// An old network response may arrive AFTER a local handoff.
	api.markSendspinLocalHandoff(map[string]any{"media_title": "Chapter 7: Circus"})
	if got := api.nowPlaying(); got.Source != "" {
		t.Fatalf("old source remained visible during handoff: %+v", got)
	}
	// No network calls under the snapshot mutex. Readers must return
	// promptly even while the old audio probe is still in progress.
	readFinished := make(chan struct{})
	go func() { _ = api.nowPlaying(); close(readFinished) }()
	select {
	case <-readFinished:
	case <-time.After(350 * time.Millisecond):
		t.Fatal("web UI status blocked behind PipeWire/MA polling")
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("MA probe never finished")
	}
	if got := api.nowPlaying(); got.Source != "" {
		t.Fatalf("pre-handoff network result revived MA: %+v", got)
	}
	// A source transition after an observed idle state also allows a
	// genuinely new external MA playback on generic ALSA/PipeWire.
	api.sendspinProbeMu.Lock()
	api.sendspinHandoffSawIdle = true
	api.sendspinProbeMu.Unlock()
	probeSendspinPipewire = func(context.Context) (bool, error) { return false, nil }
	if !api.sendspinSessionActive(true) {
		t.Fatal("fresh MA session after idle transition must become active")
	}
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
}

// If neither the MA server nor pw-dump can be reached, metadata must not
// revive a title, but idle shutdown must not assume unknown audio is silent.
func TestMAProbeFailureDoesNotReviveTitleOrAllowIdlePower(t *testing.T) {
	api, _, _ := newSendspinHandoffTestAPI(t, "playing")
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.MusicAssistant.ServerURL = "http://127.0.0.1:1"
	settings.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 60, Action: "shutdown"}}
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	probeSendspinPipewire = func(context.Context) (bool, error) {
		return false, context.DeadlineExceeded
	}
	if api.sendspinSessionActive(true) || api.nowPlaying().Source != "" {
		t.Fatal("unverified playback must never surface stale MA metadata")
	}
	if !api.sendspinActivityUncertain() || api.IdlePower("shutdown") != errIdlePowerPlaying {
		t.Fatal("idle power may not shut down when both audio checks fail")
	}
}

func TestMAPauseWithStoppedStreamKeepsActiveQueue(t *testing.T) {
	api, folderID, setMA := newSendspinHandoffTestAPI(t, "playing")
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if !api.sendspinSessionActive(true) {
		t.Fatal("expected local MA session")
	}
	if err := api.controlLocalMusicAssistant(context.Background(), "pause"); err != nil {
		t.Fatal(err)
	}
	setMA("stopped", "Chapter 7: Circus")
	if !api.sendspinSessionActive(true) {
		t.Fatal("successful MA pause must retain its session despite stopped stream")
	}
	if got := api.nowPlaying(); got.Source != "music-assistant" || got.State != "paused" || got.Title != "Chapter 7: Circus" {
		t.Fatalf("old local queue stole paused MA: %+v", got)
	}
	if err := api.ExecuteTransport(context.Background(), CommandPlayPause); err != nil {
		t.Fatal(err)
	}
	// The first UI poll occurs before the next network probe. Never expose
	// the parked local queue in this gap.
	if got := api.nowPlaying(); got.Source != "music-assistant" || got.Title != "Chapter 7: Circus" {
		t.Fatalf("local queue flashed immediately after MA resume: %+v", got)
	}
	if state, _, active := api.sendspinPlaybackSnapshot(); !active || state != "buffering" {
		t.Fatalf("resume must retain the MA session until confirmation: %s, %v", state, active)
	}
	setMA("stopped", "Chapter 7: Circus")
	if !api.sendspinSessionActive(true) || api.nowPlaying().Source != "music-assistant" {
		t.Fatal("delayed MA resume must not expose the parked local queue")
	}
	setMA("playing", "Chapter 7: Circus")
	if !api.sendspinSessionActive(true) || api.nowPlaying().State != "playing" {
		t.Fatal("resume did not restore MA")
	}
	if err := api.controlLocalMusicAssistant(context.Background(), "pause"); err != nil {
		t.Fatal(err)
	}
	setMA("stopped", "Chapter 7: Circus")
	if !api.sendspinSessionActive(true) {
		t.Fatal("second pause lost session")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
		t.Fatal(err)
	}
	if api.sendspinSessionActive(true) || api.nowPlaying().Source != "local" {
		t.Fatal("explicit local handoff did not clear MA pause")
	}
}

func TestMAResumeGraceExpiresAndDoesNotMaskLocalHandoff(t *testing.T) {
	for _, localHandoff := range []bool{false, true} {
		name := "expired"
		if localHandoff {
			name = "explicit-local-handoff"
		}
		t.Run(name, func(t *testing.T) {
			api, folderID, setMA := newSendspinHandoffTestAPI(t, "playing")
			if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
				t.Fatal(err)
			}
			if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
				t.Fatal(err)
			}
			if !api.sendspinSessionActive(true) {
				t.Fatal("expected MA session")
			}
			if err := api.controlLocalMusicAssistant(context.Background(), "pause"); err != nil {
				t.Fatal(err)
			}
			if err := api.controlLocalMusicAssistant(context.Background(), "play"); err != nil {
				t.Fatal(err)
			}
			setMA("stopped", "Chapter 7: Circus")
			if localHandoff {
				if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
					t.Fatal(err)
				}
			} else {
				api.sendspinProbeMu.Lock()
				api.sendspinResumeUntil = time.Now().Add(-time.Millisecond)
				api.sendspinProbeMu.Unlock()
			}
			if api.sendspinSessionActive(true) || api.nowPlaying().Source != "local" {
				t.Fatal("pending MA resume must not mask a real stop or local handoff")
			}
		})
	}
}

// Issue #213: a slow MA transport request must not expose the parked NAS
// queue even if the cached activity expires while the RPC is in flight.
func TestIssue213TransportPinsSourceDuringSlowCommand(t *testing.T) {
	for _, action := range []string{"pause", "stop"} {
		t.Run(action, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			api, folderID, setMA := newSendspinHandoffTestAPI(t, "idle", func(command string) {
				if command == "player_queues/"+action {
					close(started)
					<-release
				}
			})
			if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
				t.Fatal(err)
			}
			setMA("playing", "External chapter")
			if !api.sendspinSessionActive(true) || api.Player.Status().State != "paused" {
				t.Fatal("expected external source with parked NAS")
			}
			finished := make(chan error, 1)
			go func() { finished <- api.controlLocalMusicAssistant(context.Background(), action) }()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("transport request did not start")
			}
			api.sendspinProbeMu.Lock()
			api.sendspinProbeAt = time.Now().Add(-10 * time.Second)
			api.sendspinProbeMu.Unlock()
			if got := api.nowPlaying(); got.Source != "music-assistant" || got.Title != "External chapter" {
				t.Fatalf("parked NAS leaked during command: %+v", got)
			}
			unblock()
			select {
			case err := <-finished:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("transport did not complete")
			}
			if action == "pause" {
				// A stale playing response followed by stopped Sendspin
				// must not discard the accepted pause intent.
				setMA("playing", "External chapter")
				if !api.sendspinSessionActive(true) || api.nowPlaying().State != "paused" {
					t.Fatal("stale playing status erased pause intent")
				}
				setMA("stopped", "External chapter")
				if !api.sendspinSessionActive(true) || api.nowPlaying().Source != "music-assistant" {
					t.Fatal("paused MA queue disappeared after stale response")
				}
			} else {
				if got := api.nowPlaying(); got.Source != "local" || got.State != "paused" {
					t.Fatalf("confirmed stop did not restore parked NAS: %+v", got)
				}
				setMA("playing", "External chapter")
				if api.sendspinSessionActive(true) || api.nowPlaying().Source != "local" {
					t.Fatal("stale playing status revived stopped MA queue")
				}
			}
			if api.Player.Status().State != "paused" {
				t.Fatal("parked NAS resumed without user action")
			}
		})
	}
}

// Reproduce the reported NAS -> externally initiated Sendspin -> same
// NAS tile handoff using the real UI command and persistent checkpoint.
func TestIssue213ReopeningParkedNASAlbumResumesChapter(t *testing.T) {
	api, _, setMA := newSendspinHandoffTestAPI(t, "idle")
	nas := t.TempDir()
	album := filepath.Join(nas, "Hörspiel")
	if err := os.Mkdir(album, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.wav", "02.wav", "03.wav"} {
		if err := os.WriteFile(filepath.Join(album, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := store.NASSourceRef("home", "Books")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.ScanWithSources(t.TempDir(), []library.SourceRoot{{ID: ref, Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 || len(lib.Folders[0].Tracks) != 3 {
		t.Fatalf("unexpected NAS library: %+v", lib.Folders)
	}
	folder := lib.Folders[0]
	api.Library = lib
	api.Player.SetLibrary(lib)
	api.Player.SetProgressRepository(api.Store)
	track := folder.Tracks[1]
	if track.Provider != "nas" {
		t.Fatalf("not a NAS track: %+v", track)
	}
	if err := api.Store.SaveProgress(store.Progress{Provider: "nas", AccountID: track.AccountID, ContextID: folder.ID, MediaID: track.ID, ItemIndex: 1, PositionMS: 65000, DurationMS: 180000}); err != nil {
		t.Fatal(err)
	}
	h := api.Handler()
	openTile := func(restart bool) {
		t.Helper()
		rec := ttsRequest(t, h, http.MethodPost, "/api/command", fmt.Sprintf(`{"action":"folder","folder_id":%q,"restart":%t}`, folder.ID, restart))
		if rec.Code != http.StatusOK {
			t.Fatalf("NAS tile: %d %s", rec.Code, rec.Body.String())
		}
	}
	openTile(false)
	if st := api.Player.Status(); st.Index != 1 || st.Position != 65 {
		t.Fatalf("initial chapter: %+v", st)
	}
	setMA("playing", "New external chapter")
	if !api.sendspinSessionActive(true) || api.nowPlaying().Source != "music-assistant" {
		t.Fatal("MA did not take ownership")
	}
	if st := api.Player.Status(); st.State != "paused" || st.Index != 1 {
		t.Fatalf("NAS was not parked: %+v", st)
	}
	openTile(false)
	if st := api.Player.Status(); st.State != "playing" || st.Index != 1 || st.Position != 65 {
		t.Fatalf("reopened NAS tile did not resume parked chapter: %+v", st)
	}
	if api.nowPlaying().Source != "local" {
		t.Fatal("MA retained source after local takeover")
	}
	openTile(true)
	if st := api.Player.Status(); st.Index != 0 || st.Position != 0 {
		t.Fatalf("explicit restart did not start at beginning: %+v", st)
	}
}

func TestMATrackSkipKeepsSourceUntilNewMedia(t *testing.T) {
	for _, action := range []string{"next", "previous"} {
		t.Run(action, func(t *testing.T) {
			api, folderID, setMA := newSendspinHandoffTestAPI(t, "playing")
			if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
				t.Fatal(err)
			}
			if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
				t.Fatal(err)
			}
			if !api.sendspinSessionActive(true) {
				t.Fatal("expected MA session")
			}
			if err := api.controlLocalMusicAssistant(context.Background(), action); err != nil {
				t.Fatal(err)
			}
			if got := api.uiStateResponse(); !got.SendspinActive || got.SendspinTitle != "Chapter 7: Circus" || got.SendspinState != "buffering" {
				t.Fatalf("skip exposed another source: %+v", got)
			}
			setMA("playing", "Chapter 7: Circus")
			if !api.sendspinSessionActive(true) || api.uiStateResponse().SendspinState != "buffering" {
				t.Fatal("stale playing echo prematurely confirmed skip")
			}
			setMA("stopped", "Chapter 8: Adventure")
			if !api.sendspinSessionActive(true) || api.nowPlaying().Source != "music-assistant" {
				t.Fatal("temporary stopped stream exposed local queue")
			}
			setMA("playing", "Chapter 8: Adventure")
			if !api.sendspinSessionActive(true) {
				t.Fatal("new MA track not active")
			}
			if got := api.uiStateResponse(); !got.SendspinActive || got.SendspinTitle != "Chapter 8: Adventure" || got.SendspinState != "playing" {
				t.Fatalf("new track not reflected: %+v", got)
			}
		})
	}
}
