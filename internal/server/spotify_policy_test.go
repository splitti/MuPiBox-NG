package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func TestSpotifyPolicyBlocksPlaybackAndOAuth(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "spotify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	settings.Providers.Spotify.Enabled = true
	if err := st.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	status := externallyPlayingStatus
	api := &API{Store: st, Spotify: runningManager(t, &status), SpotifyAllowed: st.SpotifyAllowed}
	handler := api.Handler()
	checkBlocked := func() {
		t.Helper()
		for _, path := range []string{
			"/api/spotify/command",
			"/api/admin/spotify/auth/start",
			"/api/admin/spotify/auth/complete",
			"/api/admin/spotify/resolve",
			"/api/admin/spotify/content/bulk",
		} {
			response := ttsRequest(t, handler, http.MethodPost, path, "{}")
			if response.Code != http.StatusForbidden {
				t.Errorf("%s returned %d: %s", path, response.Code, response.Body)
			}
		}
		if err := api.executeSpotifyPlaybackTarget(context.Background(), PlaybackTarget{}); !errors.Is(err, spotify.ErrUseDisabled) {
			t.Errorf("alternate playback entry point returned %v", err)
		}
		response := ttsRequest(t, handler, http.MethodGet, "/api/spotify/status", "")
		var status spotifyStatusResponse
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status.Connected {
			t.Fatalf("disabled provider reports status %s: %v", response.Body, err)
		}
	}
	checkBlocked()

	settings.Providers.Spotify.TermsAccepted = true
	if err := st.SaveBoxSettingsWithSpotifyTerms(settings); err != nil {
		t.Fatal(err)
	}
	response := ttsRequest(t, handler, http.MethodGet, "/api/spotify/status", "")
	var enabled spotifyStatusResponse
	if err := json.Unmarshal(response.Body.Bytes(), &enabled); err != nil || !enabled.Connected {
		t.Fatalf("enabled provider reports status %s: %v", response.Body, err)
	}

	settings.Providers.Spotify.TermsAccepted = false
	if err := st.SaveBoxSettingsWithSpotifyTerms(settings); err != nil {
		t.Fatal(err)
	}
	checkBlocked()
}

func TestSpotifyPolicyOnDiskAndAcrossRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "current settings.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check := func(want bool) {
		t.Helper()
		allowed, err := store.SpotifyAllowedOnDisk(context.Background(), path)
		if err != nil || allowed != want || st.SpotifyAllowed() != want {
			t.Fatalf("disk allowed=%t, runtime allowed=%t, want %t, error=%v", allowed, st.SpotifyAllowed(), want, err)
		}
	}
	check(false)
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	settings.Providers.Spotify.Enabled = true
	if err := st.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	check(false)
	unconfirmedBackup := filepath.Join(dir, "unconfirmed.db")
	if err := st.Snapshot(unconfirmedBackup); err != nil {
		t.Fatal(err)
	}
	settings.Providers.Spotify.TermsAccepted = true
	if err := st.SaveBoxSettingsWithSpotifyTerms(settings); err != nil {
		t.Fatal(err)
	}
	check(true)
	stale := settings
	stale.Providers.Spotify.TermsAccepted = false
	if err := st.SaveBoxSettings(stale); err != nil {
		t.Fatal(err)
	}
	check(true)
	confirmedBackup := filepath.Join(dir, "confirmed.db")
	if err := st.Snapshot(confirmedBackup); err != nil {
		t.Fatal(err)
	}
	if err := st.RestoreSnapshot(unconfirmedBackup); err != nil {
		t.Fatal(err)
	}
	check(true)
	settings.Providers.Spotify.Enabled = false
	if err := st.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	check(false)
	settings.Providers.Spotify.TermsAccepted = false
	if err := st.SaveBoxSettingsWithSpotifyTerms(settings); err != nil {
		t.Fatal(err)
	}
	stale.Providers.Spotify.TermsAccepted = true
	if err := st.SaveBoxSettings(stale); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := st.RestoreSnapshot(confirmedBackup); err != nil {
		t.Fatal(err)
	}
	check(false)
	missing := filepath.Join(dir, "nonexistent.db")
	if allowed, err := store.SpotifyAllowedOnDisk(context.Background(), missing); allowed || err == nil {
		t.Fatalf("missing database allowed=%t, error=%v", allowed, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("condition unexpectedly created a database: %v", err)
	}
}

type lifecycleTestManager struct {
	spotify.PlaybackManager
	started chan struct{}
	stopped chan struct{}
}

func (m lifecycleTestManager) Run(ctx context.Context) {
	m.started <- struct{}{}
	<-ctx.Done()
	m.stopped <- struct{}{}
}

func TestSpotifyRuntimeStartsOnlyWithConsentAndRestartsAfterRevocation(t *testing.T) {
	var allowed atomic.Bool
	manager := lifecycleTestManager{started: make(chan struct{}, 2), stopped: make(chan struct{}, 2)}
	a := &API{Spotify: manager, SpotifyAllowed: allowed.Load}
	defer func() { a.backgroundContext(); a.backgroundCancel(); a.backgroundWG.Wait() }()
	await := func(ch <-chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout: %s", what)
		}
	}
	a.AlignSpotifyServices()
	if a.spotifyJobContext().Err() == nil {
		t.Fatal("disabled jobs received a live context")
	}
	select {
	case <-manager.started:
		t.Fatal("started without consent")
	default:
	}
	allowed.Store(true)
	a.AlignSpotifyServices()
	await(manager.started, "activation")
	first := a.spotifyJobContext()
	if first.Err() != nil {
		t.Fatal("enabled jobs received cancelled context")
	}
	allowed.Store(false)
	a.AlignSpotifyServices()
	await(manager.stopped, "revocation")
	if first.Err() == nil || a.spotifyJobContext().Err() == nil {
		t.Fatal("revocation left jobs alive")
	}
	allowed.Store(true)
	a.AlignSpotifyServices()
	await(manager.started, "reactivation")
	if a.spotifyJobContext().Err() != nil {
		t.Fatal("reactivation left jobs cancelled")
	}
}
