package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestSynthPianoSampleProducesValidPCM(t *testing.T) {
	for _, instrument := range []string{"piano", "epiano", "glockenspiel", "xylophone", "marimba", "musicbox", "harp"} {
		data, err := synthPianoSample("A4", instrument)
		if err != nil {
			t.Fatalf("%s: %v", instrument, err)
		}
		if len(data) <= 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
			t.Fatalf("%s: invalid WAV header", instrument)
		}
		if got := binary.LittleEndian.Uint16(data[20:22]); got != 1 {
			t.Fatalf("%s: audio format=%d want PCM", instrument, got)
		}
		if got := binary.LittleEndian.Uint32(data[24:28]); got != 48000 {
			t.Fatalf("%s: sample rate=%d want 48000", instrument, got)
		}
		if bytes.Count(data[44:], []byte{0, 0}) == len(data[44:])/2 {
			t.Fatalf("%s: generated sample is silent", instrument)
		}
	}
	if _, err := synthPianoSample("H4", "piano"); err == nil {
		t.Fatal("invalid note accepted")
	}
	if _, err := synthPianoSample("C4", "kazoo"); err == nil {
		t.Fatal("invalid instrument accepted")
	}
}

func TestPianoVoicesStayShortAndPercussive(t *testing.T) {
	limits := map[string]float64{
		"piano":        1.30,
		"epiano":       1.10,
		"glockenspiel": 0.85,
		"xylophone":    0.60,
		"marimba":      0.80,
		"musicbox":     0.95,
		"harp":         1.10,
	}
	for instrument, maxSeconds := range limits {
		voice, err := newPianoVoice("C4", instrument, 60)
		if err != nil {
			t.Fatalf("%s: %v", instrument, err)
		}
		seconds := float64(voice.totalSamples) / pianoSampleRate
		if seconds > maxSeconds {
			t.Fatalf("%s duration %.3fs exceeds %.3fs", instrument, seconds, maxSeconds)
		}
		if voice.decayStep >= 1 {
			t.Fatalf("%s must use a decaying envelope", instrument)
		}
	}
}

func TestPianoStreamCommandUsesLowLatencyPipeWireBus(t *testing.T) {
	cmd := pianoStreamCommand(context.Background())
	args := strings.Join(cmd.Args, " ")
	for _, want := range []string{"pw-cat", "--playback", "--raw", "--rate=48000", "--channels=2", "--latency=20ms", "--target=mupibox_audio_bus"} {
		if !strings.Contains(args, want) {
			t.Fatalf("piano stream command missing %q: %s", want, args)
		}
	}
}

func TestPianoMixerRendersVoiceImmediately(t *testing.T) {
	voice, err := newPianoVoice("A4", "piano", 50)
	if err != nil {
		t.Fatal(err)
	}
	player := &pianoStreamPlayer{voices: []pianoActiveVoice{voice}}
	buf := make([]byte, pianoChunkFrames*4)
	player.renderChunk(buf)
	nonZero := false
	for i := 0; i < len(buf); i += 2 {
		if binary.LittleEndian.Uint16(buf[i:i+2]) != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("first 10 ms mixer chunk is silent")
	}
	if got := len(player.voices); got != 1 {
		t.Fatalf("voice should still be active after first chunk, got %d voices", got)
	}
	if got := player.voices[0].position; got != pianoChunkFrames {
		t.Fatalf("voice position=%d want %d", got, pianoChunkFrames)
	}
}

func TestPianoMixerSmoothsPolyphonyGain(t *testing.T) {
	v1, err := newPianoVoice("C4", "piano", 60)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := newPianoVoice("E4", "piano", 60)
	if err != nil {
		t.Fatal(err)
	}
	player := &pianoStreamPlayer{
		voices:  []pianoActiveVoice{v1, v2},
		mixGain: 1,
	}
	buf := make([]byte, pianoChunkFrames*4)
	player.renderChunk(buf)
	target := 1 / math.Sqrt(2)
	if player.mixGain <= target || player.mixGain >= 1 {
		t.Fatalf("mix gain should glide between 1 and %.3f after first chunk, got %.3f", target, player.mixGain)
	}

	for i := 0; i < 10; i++ {
		player.renderChunk(buf)
	}
	if math.Abs(player.mixGain-target) > 0.02 {
		t.Fatalf("mix gain did not converge to %.3f, got %.3f", target, player.mixGain)
	}

	player.voices = nil
	player.renderChunk(buf)
	if player.mixGain != 1 {
		t.Fatalf("silent mixer should reset gain to 1, got %.3f", player.mixGain)
	}
}

func TestRetiredPianoNeverExposesNativeHomeItem(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
		Services:      store.ServiceSettings{Piano: store.PianoServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID:     "apps",
		Labels: map[string]string{"de": "Apps"},
		Rows: []store.Row{{
			ID:       "piano",
			Labels:   map[string]string{"de": "Piano"},
			Provider: "piano",
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db, Player: testPlayer(t)}
	if items := api.homeItemsForRow(HomeRowConfig{Provider: "piano"}); len(items) != 0 {
		t.Fatalf("retired native provider exposed: %#v", items)
	}
}

func TestPianoStreamClosesAfterLongSilence(t *testing.T) {
	player := &pianoStreamPlayer{running: true}
	buf := make([]byte, pianoChunkFrames*4)
	for i := 0; i < pianoIdleChunks-1; i++ {
		if player.renderChunk(buf) {
			t.Fatalf("stream closed too early after %d chunks", i+1)
		}
	}
	if !player.renderChunk(buf) {
		t.Fatal("stream must close after pianoIdleChunks silent chunks")
	}
	if player.running {
		t.Fatal("closed stream must be marked not running so the next note reopens it")
	}
}
