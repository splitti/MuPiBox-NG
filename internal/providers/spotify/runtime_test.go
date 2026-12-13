package spotify

import "testing"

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
