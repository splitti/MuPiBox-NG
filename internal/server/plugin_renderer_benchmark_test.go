package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

// Opt-in hardware benchmark fixture. Run in a private loopback network namespace.
// All settings, app files and sessions belong to this test process.
func TestRendererBenchHost(t *testing.T) {
	path := os.Getenv("RUN_BUNDLE")
	if path == "" {
		t.Skip("set RUN_BUNDLE to a benchmark package to start the isolated Qt test host")
	}
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	bundle, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	manager := pluginAppManager()
	if _, err := manager.Install(bundle, []string{"storage", "controller", "audio"}); err != nil {
		t.Fatal(err)
	}
	// Seed the same persisted settings as the game's two volume sliders.
	if os.Getenv("RUN_TEST_MUTED_LEVELS") == "1" {
		if err := manager.StorageSet("community.mupi-run-native", "volumeLevels", json.RawMessage(`{"music":0,"effects":0}`)); err != nil {
			t.Fatal(err)
		}
	}
	// Only this fixture's installation under t.TempDir() is modified.
	if os.Getenv("RUN_TEST_MISSING_COLLECT") == "1" {
		asset, err := manager.File("community.mupi-run-native", "assets/audio/collect.wav")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(asset); err != nil {
			t.Fatal(err)
		}
	}
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	cfg, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	api.Player, err = core.New(api.Library, api.NewAudioBackend(), cfg.Audio.StartupVolume)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Player.Close()
	cfg.Audio.StartSoundEnabled = false
	cfg.Audio.SystemSoundsConfigured = true
	cfg.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	if err := db.SaveBoxSettings(store.NormalizeBoxSettings(cfg)); err != nil {
		t.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	player := api.pianoPlayer()
	auditAudio := os.Getenv("RUN_AUDIT_RENDERER_EXIT") == "1"
	nonzero := false // guarded by the player mutex
	if os.Getenv("RUN_TEST_PIPEWIRE") == "1" {
		if os.Getenv("PIPEWIRE_REMOTE") != "mupi-run-qa" || auditAudio {
			t.Fatal("use the private mupi-run-qa socket and audit its monitor externally")
		}
		defer player.stop()
	} else {
		player.running = true
		drainBenchMixer(ctx, player, &nonzero)
	}

	handler := api.Handler()
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/bridge") {
			handler.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		r.Body.Close()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var call struct{ Method string }
		_ = json.Unmarshal(body, &call)
		start := time.Now()
		handler.ServeHTTP(w, r)
		if strings.HasPrefix(call.Method, "audio.") {
			fmt.Printf("AUDIO %s %.2f\n", call.Method, float64(time.Since(start).Microseconds())/1000)
		}
	})}
	listener, err := net.Listen("tcp4", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	go func() { <-ctx.Done(); _ = server.Close() }()
	fmt.Println("BENCH_HOST_READY")
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
	if auditAudio {
		player.mu.Lock()
		defer player.mu.Unlock()
		if !nonzero || player.pluginMusic != nil || len(player.pluginClips) > 0 {
			t.Fatalf("client cleanup: mixed nonzero PCM=%v, active music=%v, effects=%d", nonzero, player.pluginMusic != nil, len(player.pluginClips))
		}
		fmt.Println("BENCH_CRASH_AUDIO_RELEASED")
	}

}

// The default benchmark measures the mixer while keeping the physical output silent.
func drainBenchMixer(ctx context.Context, player *pianoStreamPlayer, nonzero *bool) {
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				player.mu.Lock()
				for i := 0; i < pluginAudioSampleRate/100; i++ {
					sample := player.mixPluginAudio()
					if sample != 0 {
						*nonzero = true
					}
				}
				player.prunePluginAudio()
				player.mu.Unlock()
			}
		}
	}()
}
