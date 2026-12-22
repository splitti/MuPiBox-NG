package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestSystemSoundUploadHelpers(t *testing.T) {
	if !validSystemSoundEvent("button") || !validSystemSoundEvent("startup") || !validSystemSoundEvent("shutdown") || !validSystemSoundEvent("battery") {
		t.Fatal("expected all supported system sound events to be valid")
	}
	if validSystemSoundEvent("other") {
		t.Fatal("unexpected custom system sound event accepted")
	}
	if got := supportedSystemSoundExtension("sound.WAV"); got != ".wav" {
		t.Fatalf("wav extension=%q", got)
	}
	if got := supportedSystemSoundExtension("sound.exe"); got != "" {
		t.Fatalf("unsupported extension accepted: %q", got)
	}
	wav := []byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'A', 'V', 'E'}
	if !validSystemSoundMagic(wav, ".wav") {
		t.Fatal("valid WAV header rejected")
	}
	if validSystemSoundMagic([]byte("not audio"), ".wav") {
		t.Fatal("invalid WAV header accepted")
	}
	if got := safeCustomSystemSoundName("  My   Sound  ", "fallback.wav"); got != "My Sound" {
		t.Fatalf("normalized name=%q", got)
	}
	if got := safeCustomSystemSoundName("", "my-file.mp3"); got != "my-file" {
		t.Fatalf("fallback name=%q", got)
	}
}

func TestSystemSoundCommandUsesCentralBusAndLiveBoxVolume(t *testing.T) {
	for _, volume := range []int{0, 42, 100} {
		cmd := systemSoundCommand(context.Background(), "/tmp/example.wav", volume)
		args := strings.Join(cmd.Args, " ")
		if !strings.Contains(args, "--audio-device=pipewire/mupibox_audio_bus") {
			t.Fatalf("system sound does not use central audio bus: %s", args)
		}
		if !strings.Contains(args, "--volume="+strconv.Itoa(volume)) {
			t.Fatalf("box volume %d was not preserved: %s", volume, args)
		}
		if !strings.Contains(args, "--audio-format=float") {
			t.Fatalf("a WAV system sound would be silent at a low box volume: %s", args)
		}
	}
}

func TestSystemSoundCommandForDeviceUsesExactPreviewOutput(t *testing.T) {
	cmd := systemSoundCommandForDevice(context.Background(), "/tmp/example.wav", 37, "alsa/dmix:CARD=USB,DEV=0")
	joined := strings.Join(cmd.Args, " ")
	if !strings.Contains(joined, "--audio-device=alsa/dmix:CARD=USB,DEV=0") {
		t.Fatalf("direct hardware preview lost selected device: %s", joined)
	}
	if !strings.Contains(joined, "--volume=37") {
		t.Fatalf("direct hardware preview lost box volume: %s", joined)
	}
}

func phase23DisabledSoundAPI(t *testing.T) *API {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.EnsureBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "en",
		TTS:           store.TTSSettings{Language: "de"},
		Audio: store.AudioSettings{
			StartupVolume:          30,
			MaxVolume:              60,
			SystemSoundsConfigured: true,
			StartSoundEnabled:      false,
			ShutdownSoundEnabled:   false,
		},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &API{Store: db}
}

func TestPhase23StartupSoundReadyMarkerIsLocalOnly(t *testing.T) {
	api := phase23DisabledSoundAPI(t)
	h := api.Handler()

	local := httptest.NewRequest(http.MethodPost, "/api/ui/system-sound/startup-ready", strings.NewReader(`{}`))
	local.RemoteAddr = "127.0.0.1:12345"
	localRec := httptest.NewRecorder()
	h.ServeHTTP(localRec, local)
	if localRec.Code != http.StatusNoContent {
		t.Fatalf("local startup-ready status=%d body=%s", localRec.Code, localRec.Body.String())
	}

	remote := httptest.NewRequest(http.MethodPost, "/api/ui/system-sound/startup-ready", strings.NewReader(`{}`))
	remote.RemoteAddr = "192.0.2.10:12345"
	remoteRec := httptest.NewRecorder()
	h.ServeHTTP(remoteRec, remote)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("remote startup-ready status=%d body=%s", remoteRec.Code, remoteRec.Body.String())
	}
}

func TestPhase23ShutdownGuardIsLocalAndOneShot(t *testing.T) {
	api := phase23DisabledSoundAPI(t)
	h := api.Handler()
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/internal/system-sound/shutdown-blocking", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("guard call %d status=%d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}
	if !api.shutdownSoundPlayed.Load() {
		t.Fatal("shutdown guard did not latch the one-shot marker")
	}

	remote := httptest.NewRequest(http.MethodPost, "/api/internal/system-sound/shutdown-blocking", nil)
	remote.RemoteAddr = "192.0.2.10:12345"
	remoteRec := httptest.NewRecorder()
	h.ServeHTTP(remoteRec, remote)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("remote guard status=%d body=%s", remoteRec.Code, remoteRec.Body.String())
	}
}

func TestSystemSoundBlockingWaitsForPlayerExit(t *testing.T) {
	dir := t.TempDir()
	mpv := filepath.Join(dir, "mpv")
	if err := os.WriteFile(mpv, []byte("#!/usr/bin/env bash\nsleep 0.18\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	player := &systemSoundPlayer{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	if err := player.start(ctx, systemSoundAsset{ID: "test", File: "/tmp/test.wav"}, 30, true); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < 150*time.Millisecond {
		t.Fatalf("blocking shutdown playback returned too early after %s", elapsed)
	}
}

func TestShutdownSoundDrainGraceOnlyAppliesWhenSoundPlayed(t *testing.T) {
	started := time.Now()
	waitForShutdownAudioDrain(false)
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("disabled shutdown sound added unexpected delay: %s", elapsed)
	}

	started = time.Now()
	waitForShutdownAudioDrain(true)
	if elapsed := time.Since(started); elapsed < shutdownSoundDrainGrace-50*time.Millisecond {
		t.Fatalf("shutdown audio drain grace returned too early after %s", elapsed)
	}
}

func TestDisabledShutdownSoundKeepsFastPoweroffPath(t *testing.T) {
	api := phase23DisabledSoundAPI(t)
	started := time.Now()
	if err := api.PlayShutdownSoundOnceBlocking(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 150*time.Millisecond {
		t.Fatalf("disabled shutdown sound should not slow poweroff, took %s", elapsed)
	}
}

func TestShutdownSoundCannotBePreemptedByOtherSystemSounds(t *testing.T) {
	api := &API{}
	api.shutdownSoundPlayed.Store(true)
	if err := api.PlayConfiguredSystemSound("startup"); err != nil {
		t.Fatalf("startup sound should be suppressed while shutdown sound owns the player: %v", err)
	}
	if err := api.PlayConfiguredSystemSound("button"); err != nil {
		t.Fatalf("button sound should be suppressed while shutdown sound owns the player: %v", err)
	}
}

func TestClaimedPlayerRejectsLateSoundsWithoutKillingShutdownClip(t *testing.T) {
	dir := t.TempDir()
	mpv := filepath.Join(dir, "mpv")
	if err := os.WriteFile(mpv, []byte("#!/usr/bin/env bash\nsleep 0.3\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	player := &systemSoundPlayer{}
	player.claimShutdown(true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	asset := systemSoundAsset{ID: "test", File: "/tmp/test.wav"}
	done := make(chan error, 1)
	go func() {
		done <- player.launch(ctx, asset, 30, true, "pipewire/mupibox_audio_bus", true)
	}()
	time.Sleep(100 * time.Millisecond)
	// A late startup/button sound must be refused instead of killing the clip.
	if err := player.start(ctx, asset, 30, false); !errors.Is(err, errSystemSoundSuperseded) {
		t.Fatalf("late sound err=%v, want errSystemSoundSuperseded", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("shutdown clip was interrupted: %v", err)
	}
	player.claimShutdown(false)
	if err := player.start(ctx, asset, 30, true); err != nil {
		t.Fatalf("released player must accept sounds again: %v", err)
	}
}

func TestShutdownSoundFallbackAndExistingSelection(t *testing.T) {
	api := phase23DisabledSoundAPI(t)
	old := systemSoundDir
	systemSoundDir = t.TempDir()
	t.Cleanup(func() { systemSoundDir = old })
	writeAsset := func(id string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(systemSoundDir, id+".wav"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeAsset(defaultShutdownSoundID)
	settings, _, err := api.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Audio.ShutdownSoundEnabled = true
	settings.Audio.ShutdownSoundID = "classic_shutdown"
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	asset, enabled, err := api.configuredSystemSound("shutdown")
	if err != nil || !enabled || asset.ID != defaultShutdownSoundID {
		t.Fatalf("fallback=%+v enabled=%v err=%v", asset, enabled, err)
	}
	saved, _, err := api.Store.LoadBoxSettings()
	if err != nil || saved.Audio.ShutdownSoundID != "classic_shutdown" {
		t.Fatal("existing preference was modified")
	}
	writeAsset("classic_shutdown")
	asset, enabled, err = api.configuredSystemSound("shutdown")
	if err != nil || !enabled || asset.ID != "classic_shutdown" {
		t.Fatalf("existing sound ignored: %+v %v %v", asset, enabled, err)
	}
	settings.Audio.ShutdownSoundEnabled = false
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, enabled, err = api.configuredSystemSound("shutdown"); err != nil || enabled {
		t.Fatalf("disabled sound played: %v %v", enabled, err)
	}
}

func TestLongPressShutdownCueHonorsSwitchesAndDoesNotRepeat(t *testing.T) {
	old := systemSoundDir
	systemSoundDir = t.TempDir()
	t.Cleanup(func() { systemSoundDir = old })
	for _, id := range []string{defaultShutdownSoundID, "classic_shutdown"} {
		if err := os.WriteFile(filepath.Join(systemSoundDir, id+".wav"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mpv"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$SOUND_LOG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name, id         string
		button, shutdown bool
		want             []string
	}{
		{"silent", "classic_shutdown", false, false, nil},
		{"button-only", "classic_shutdown", true, false, []string{defaultShutdownSoundID}},
		{"shutdown-only", defaultShutdownSoundID, false, true, []string{defaultShutdownSoundID}},
		{"old-missing", "shutdown_missing", true, true, []string{defaultShutdownSoundID}},
		{"classic-installed", "classic_shutdown", true, true, []string{defaultShutdownSoundID, "classic_shutdown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := phase23DisabledSoundAPI(t)
			settings, _, err := api.Store.LoadBoxSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.Audio.ButtonSoundEnabled = tc.button
			settings.Audio.ShutdownSoundEnabled = tc.shutdown
			settings.Audio.ShutdownSoundID = tc.id
			if err := api.Store.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "played")
			t.Setenv("SOUND_LOG", file)
			if err := api.PlayLongPressShutdownSoundOnceBlocking(time.Second); err != nil {
				t.Fatal(err)
			}
			if err := api.PlayShutdownSoundOnceBlocking(time.Second); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(file)
			var got []string
			for _, line := range strings.Split(string(raw), "\n") {
				if strings.HasSuffix(line, ".wav") {
					got = append(got, strings.TrimSuffix(filepath.Base(line), ".wav"))
				}
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("played %v want %v", got, tc.want)
			}
		})
	}
}
