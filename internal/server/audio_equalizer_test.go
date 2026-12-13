package server

import (
	"math"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestEqualizerLiveControls(t *testing.T) {
	p := store.EqualizerProfile{Enabled: true, Preamp: -6, Bands: [8]float64{1, 2, 3, 4, 5, 6, 7, 8}}
	if err := validateEqualizerProfile(p); err != nil {
		t.Fatal(err)
	}
	got := equalizerProps(p)
	for _, item := range []string{`"preamp:Mult"`, `"band1:Gain" 1`, `"band8:Gain" 8`} {
		if !strings.Contains(got, item) {
			t.Fatalf("missing %q from %s", item, got)
		}
	}
	if math.Abs(math.Pow(10, p.Preamp/20)-0.5011872336272722) > 1e-9 {
		t.Fatal("preamp conversion")
	}
}

func TestEqualizerAutomaticHeadroom(t *testing.T) {
	flat := store.EqualizerProfile{Enabled: true}
	if got := equalizerEffectivePreamp(flat); got != 0 {
		t.Fatalf("flat EQ should be unity, got %g", got)
	}
	bass := store.EqualizerProfile{Enabled: true, Bands: [8]float64{12, 5, -1.5, -5, -2.5, 1, 2.5, 6.5}}
	got := equalizerEffectivePreamp(bass)
	if got > -12 || got < -24 {
		t.Fatalf("unexpected automatic headroom %.1f dB", got)
	}
	if got != -12.5 {
		t.Fatalf("Bluetooth boost should match Python startup headroom, got %g", got)
	}
	allHigh := store.EqualizerProfile{Enabled: true, Bands: [8]float64{12, 12, 12, 12, 12, 12, 12, 12}}
	if got := equalizerEffectivePreamp(allHigh); got != -23 {
		t.Fatalf("all-band boost headroom must match Python start, got %g", got)
	}
	bass.Preamp = -30
	if got = equalizerEffectivePreamp(bass); got != -30 {
		t.Fatalf("user's stronger attenuation should be preserved, got %g", got)
	}
	flat.Preamp = 6
	if got = equalizerEffectivePreamp(flat); got != 0 {
		t.Fatalf("positive flat preamp should not cause clipping, got %g", got)
	}
}

func TestEqualizerCaptureNodeMustHaveMatchingOutput(t *testing.T) {
	plain := `[{"id":17,"info":{"props":{"node.name":"mupibox_audio_bus","node.description":"MuPiBox Audio Bus"}}},{"id":22,"info":{"props":{"node.name":"mupibox_audio_bus_output","node.description":"MuPiBox Audio Bus Output"}}}]`
	if _, err := equalizerCaptureNodeID(plain); err == nil {
		t.Fatal("plain loopback must not be treated as an equalizer")
	}
	filtered := `[{"id":17,"info":{"props":{"node.name":"mupibox_audio_bus","node.description":"MuPiBox Audio Bus"}}},{"id":22,"info":{"props":{"node.name":"mupibox_audio_bus_output","node.description":"MuPiBox EQ Output"}}}]`
	id, err := equalizerCaptureNodeID(filtered)
	if err != nil || id != 17 {
		t.Fatalf("expected EQ capture 17, got %d %v", id, err)
	}
	if _, err := equalizerCaptureNodeID("broken"); err == nil {
		t.Fatal("invalid graph accepted")
	}
}

func TestEqualizerRejectsOutOfRange(t *testing.T) {
	for _, gain := range []float64{13, -13, math.NaN(), math.Inf(1)} {
		p := store.EqualizerProfile{}
		p.Bands[2] = gain
		if err := validateEqualizerProfile(p); err == nil {
			t.Errorf("accepted invalid band %v", gain)
		}
	}
}
