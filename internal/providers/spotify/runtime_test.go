package spotify

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEffectivePlaybackBackendFallsBackWithoutSoloistKey(t *testing.T) {
	got, fallback := EffectivePlaybackBackend("soloist", "")
	if got != "go-librespot" || !fallback {
		t.Fatalf("got backend=%q fallback=%v", got, fallback)
	}
}

func TestEffectivePlaybackBackendKeepsSoloistWithKey(t *testing.T) {
	got, fallback := EffectivePlaybackBackend("soloist", "secret")
	if got != "soloist" || fallback {
		t.Fatalf("got backend=%q fallback=%v", got, fallback)
	}
}

func TestEffectivePlaybackBackendKeepsGoLibrespot(t *testing.T) {
	got, fallback := EffectivePlaybackBackend("go-librespot", "")
	if got != "go-librespot" || fallback {
		t.Fatalf("got backend=%q fallback=%v", got, fallback)
	}
}

func TestRemovingTheSoloistKeyRemovesBothCopies(t *testing.T) {
	dir := t.TempDir()
	stored := filepath.Join(dir, "soloist-data", "credentials", "api_key")
	if err := os.MkdirAll(filepath.Dir(stored), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stored, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteSoloistRuntimeConfig(dir, "synthetic", "soloist", 20); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stored); err != nil {
		t.Fatal("a kept key lost its copy: ", err)
	}
	if err := WriteSoloistRuntimeConfig(dir, "", "soloist", 20); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{stored, filepath.Join(dir, "soloist-api-key")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Error("still there: ", file)
		}
	}
}
