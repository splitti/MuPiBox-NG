package server

import (
	"context"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

func TestIncomingSendspinPausesNASAndOwnsTransport(t *testing.T) {
	api, folder, setMA := newSendspinHandoffTestAPI(t, "idle")
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
		t.Fatal(err)
	}
	before := api.Player.Status()
	setMA("playing", "External song")
	// No browser or touch requests needed: run the background tick.
	api.sendspinProbeMu.Lock()
	api.sendspinProbeAt = time.Time{}
	api.sendspinProbeMu.Unlock()
	api.monitorSendspinTick()
	local := api.Player.Status()
	if local.State != "paused" || local.PlaybackSession != before.PlaybackSession || local.FolderID != before.FolderID || local.Index != before.Index {
		t.Fatalf("NAS session not preserved: %+v", local)
	}
	if got := api.nowPlaying(); got.Source != "music-assistant" || got.Title != "External song" || got.State != "playing" {
		t.Fatalf("wrong active source: %+v", got)
	}
	if ui := api.uiStateResponse(); !ui.SendspinActive || ui.SendspinTitle != "External song" || ui.SendspinState != "playing" {
		t.Fatalf("wrong touch state: %+v", ui)
	}
	if err := api.ExecuteTransport(context.Background(), CommandPlayPause); err != nil {
		t.Fatal(err)
	}
	if got := api.nowPlaying(); got.Source != "music-assistant" || got.State != "paused" {
		t.Fatalf("transport did not pause MA: %+v", got)
	}
	if api.Player.Status().State != "paused" {
		t.Fatal("NAS resumed unexpectedly")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
		t.Fatal(err)
	}
	if got := api.nowPlaying(); got.Source != "local" || got.State != "playing" {
		t.Fatalf("return to NAS failed: %+v", got)
	}
}

func TestIncomingSendspinSameTrackWithRealStreamAndStaleFence(t *testing.T) {
	api, folder, setMA := newSendspinHandoffTestAPI(t, "playing")
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
		t.Fatal(err)
	}
	setMA("playing", "Chapter 7: Circus")
	if api.sendspinSessionActive(true) || api.Player.Status().State != "playing" {
		t.Fatal("stale previous title interrupted NAS")
	}
	probeSendspinPipewire = func(context.Context) (bool, error) { return true, nil }
	if !api.sendspinSessionActive(true) || api.Player.Status().State != "paused" {
		t.Fatal("actual restarted stream did not take over")
	}
}

func TestIncomingSendspinBlockedByParentalControlKeepsNAS(t *testing.T) {
	api, folder, setMA := newSendspinHandoffTestAPI(t, "idle")
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.BlockedProviders = []string{"music-assistant"}
	settings.Providers.MusicAssistant.PlayerID = "another-room-speaker"
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
		t.Fatal(err)
	}
	setMA("playing", "Forbidden external track")
	if api.sendspinSessionActive(true) {
		t.Fatal("blocked MA became active")
	}
	if api.Player.Status().State != "playing" {
		t.Fatal("allowed NAS was interrupted")
	}
	state, _, err := api.musicAssistantLocalPlayback(context.Background())
	if err != nil || state != "paused" {
		t.Fatalf("MA not paused: %s %v", state, err)
	}
	if api.sendspinSessionActive(true) || api.nowPlaying().Source != "local" {
		t.Fatal("rejected paused MA stole controls")
	}
}

func TestIncomingSendspinPausesSpotifyWithoutPausingItself(t *testing.T) {
	api, _, _ := newSendspinHandoffTestAPI(t, "playing")
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{spotifyPlayingTrack(false)}}
	manager := &fakeSpotifyManager{client: client}
	manager.setStatus(spotifyPlayingTrack(true))
	client.pauseFunc = func(context.Context) error { manager.setStatus(spotifyPlayingTrack(false)); return nil }
	api.Spotify = manager
	if !api.sendspinSessionActive(true) || client.pauseCallCount() != 1 {
		t.Fatal("Spotify not yielded")
	}
	state, _, err := api.musicAssistantLocalPlayback(context.Background())
	if err != nil || state != "playing" || api.nowPlaying().Source != "music-assistant" {
		t.Fatalf("incoming MA paused itself: %s %v", state, err)
	}
}

func TestIncomingSendspinPipewireFallbackDoesNotRequireMAAPI(t *testing.T) {
	api, folder, _ := newSendspinHandoffTestAPI(t, "idle")
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	settings, _, _ := api.Store.LoadBoxSettings()
	settings.Providers.MusicAssistant.ServerURL = "http://127.0.0.1:1"
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	probeSendspinPipewire = func(context.Context) (bool, error) { return true, nil }
	if !api.sendspinSessionActive(true) || api.Player.Status().State != "paused" {
		t.Fatal("verified stream was ignored")
	}
	if ui := api.uiStateResponse(); !ui.SendspinActive || ui.SendspinState != "playing" {
		t.Fatalf("missing fallback touch state: %+v", ui)
	}
}
