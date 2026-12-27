package spotify

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const SoloistWebSocketURL = "ws://127.0.0.1:9090"

// EffectivePlaybackBackend keeps Spotify usable when Soloist is selected but
// cannot start yet because no API key has been configured. The saved admin
// preference is not changed; once a key exists, the next backend restart uses
// Soloist automatically. Until then go-librespot is the safe local fallback.
func EffectivePlaybackBackend(configured, soloistAPIKey string) (backend string, fallback bool) {
	backend = strings.TrimSpace(configured)
	if backend == "" {
		backend = "soloist"
	}
	if backend == "soloist" && strings.TrimSpace(soloistAPIKey) == "" {
		return "go-librespot", true
	}
	return backend, false
}

// WriteSoloistRuntimeConfig exports only the small set of values the
// separately managed Soloist process needs. The API key remains outside the
// browser-visible BoxSettings object and is written with mode 0600.
func WriteSoloistRuntimeConfig(configDir, apiKey, backend string, startupVolume int) error {
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return err
	}
	keyPath := filepath.Join(configDir, "soloist-api-key")
	if strings.TrimSpace(apiKey) == "" {
		_ = os.Remove(keyPath)
		// Soloist's own copy, written by run-soloist.sh.
		_ = os.Remove(filepath.Join(configDir, "soloist-data", "credentials", "api_key"))
	} else if err := os.WriteFile(keyPath, []byte(strings.TrimSpace(apiKey)+"\n"), 0600); err != nil {
		return fmt.Errorf("spotify: write soloist api key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "playback-backend"), []byte(backend+"\n"), 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(configDir, "startup-volume"), []byte(strconv.Itoa(startupVolume)+"\n"), 0600)
}
