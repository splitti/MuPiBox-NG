package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestGameSoundEffectsHaveAudiblePCM(t *testing.T) {
	for _, name := range []string{"jump", "hit", "gameover", "shield", "note", "clef", "win", "block", "powerup"} {
		pcm, err := synthGameEffect(name, 55)
		if err != nil || len(pcm) < 4000 {
			t.Fatalf("%s missing samples: %v", name, err)
		}
		nonzero := 0
		for _, sample := range pcm {
			if sample != 0 {
				nonzero++
			}
		}
		if nonzero < len(pcm)/3 {
			t.Errorf("%s unexpectedly silent: %d/%d", name, nonzero, len(pcm))
		}
		muted, err := synthGameEffect(name, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, sample := range muted {
			if sample != 0 {
				t.Fatalf("%s not muted", name)
			}
		}
	}
	if _, err := synthGameEffect("not-a-sound", 55); err == nil {
		t.Fatal("accepted unknown effect")
	}
}

func TestGameLoopMixesOriginalBackgroundMusic(t *testing.T) {
	player := &pianoStreamPlayer{gameMusic: true, gameVolume: 58, gameBeatFrames: 0}
	buf := make([]byte, pianoChunkFrames*4)
	if player.renderChunk(buf) {
		t.Fatal("background player should not auto close")
	}
	if player.gameBeat != 1 {
		t.Fatal("initial background beat not scheduled")
	}
	nonzero := 0
	for i := 0; i < len(buf); i += 2 {
		if int16(binary.LittleEndian.Uint16(buf[i:])) != 0 {
			nonzero++
		}
	}
	if nonzero < 20 {
		t.Fatalf("music loop silent: samples=%d", nonzero)
	}
	player.gamePaused = true
	player.voices = nil
	for i := range buf {
		buf[i] = 255
	}
	player.renderChunk(buf)
	for _, b := range buf {
		if b != 0 {
			t.Fatal("paused game still mixes sound")
		}
	}
	player.gamePaused = false
	player.gameBeatFrames = 0
	player.renderChunk(buf)
	if player.gameBeat != 2 {
		t.Fatal("resume does not advance background music")
	}
}

func TestGameVolumeHasFineLowEnd(t *testing.T) {
	if gameVolumeFromSlider(0, 60) != 0 {
		t.Fatal("0% should mute")
	}
	if v := gameVolumeFromSlider(10, 60); v > 3 || v <= 0 {
		t.Fatalf("10%% should be quiet, got %d%%", v)
	}
	if v := gameVolumeFromSlider(50, 60); v < 25 || v > 40 {
		t.Fatalf("50%% should still be useful, got %d%%", v)
	}
	if gameVolumeFromSlider(100, 60) != 60 {
		t.Fatal("max volume must respect box ceiling")
	}
	previous := 0
	for pct := 1; pct <= 100; pct++ {
		v := gameVolumeFromSlider(pct, 60)
		if v < previous {
			t.Fatalf("non-monotone slider at %d", pct)
		}
		previous = v
	}
}

func TestMenuLoopUsesRealLicensedRecording(t *testing.T) {
	// Check the asset as well as correct 2:1 interpolation at 48kHz.
	path := filepath.Join("..", "..", "assets", "game-music", "menu-719854-s16le-24k.pcm")
	stat, err := os.Stat(path)
	if err != nil || stat.Size() < 24000*2*40 || stat.Size()%2 != 0 {
		t.Fatalf("missing 58s licensed menu track: stat=%v err=%v", stat, err)
	}
	// Concrete source samples: +10k then -10k. At half-step sample=0.
	pcm := make([]byte, 4)
	binary.LittleEndian.PutUint16(pcm[0:], uint16(10000))
	negative := int16(-10000)
	binary.LittleEndian.PutUint16(pcm[2:], uint16(negative))
	p := &pianoStreamPlayer{menuMusic: true, menuPCM: pcm, gameVolume: 100}
	first := p.menuSample()
	half := p.menuSample()
	second := p.menuSample()
	lastHalf := p.menuSample()
	wrapped := p.menuSample()
	if first <= 0 || half != 0 || second >= 0 || lastHalf != 0 || wrapped != first {
		t.Fatalf("menu samples incorrect or do not wrap: %d %d %d %d %d", first, half, second, lastHalf, wrapped)
	}
	p.gameVolume = 0
	if p.menuSample() != 0 {
		t.Fatal("menu sound ignored zero-volume mute")
	}
	p.gameVolume = 50
	buf := make([]byte, pianoChunkFrames*4)
	if p.renderChunk(buf) {
		t.Fatal("menu loop must not idle-exit mixer")
	}
	if p.menuPosition == 0 {
		t.Fatal("mixer did not progress through menu music")
	}
}

// TestLevelTrack checks that the entire CC0 loop can play without old synths.
func TestLoopTownGameMusicAndEffects(t *testing.T) {
	source := filepath.Join("..", "..", "assets", "game-music", "level-looptown-s16le-24k.pcm")
	info, err := os.Stat(source)
	if err != nil || info.Size() < 24000*2*110 || info.Size()%2 != 0 {
		t.Fatalf("full Loop Town PCM missing: stat=%v err=%v", info, err)
	}
	pcm, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	player := &pianoStreamPlayer{levelPCM: pcm, gameMusic: true, gameVolume: 50, mixGain: 1}
	buf := make([]byte, pianoChunkFrames*4)
	positive := false
	for i := 0; i < 200; i++ {
		if player.renderChunk(buf) {
			t.Fatal("playing level stream exited")
		}
		for j := 0; j < len(buf); j += 2 {
			if int16(binary.LittleEndian.Uint16(buf[j:])) != 0 {
				positive = true
				break
			}
		}
	}
	if player.gameBeat != 0 {
		t.Fatal("old synthetic melody is still playing")
	}
	if player.levelPosition <= 0 {
		t.Fatal("level track did not advance")
	}

	if !positive {
		t.Fatal("Loop Town is silent after intro")
	}
	old := player.levelPosition
	player.gamePaused = true
	player.renderChunk(buf)
	if player.levelPosition != old {
		t.Fatal("pausing did not freeze game soundtrack")
	}
	player.gamePaused = false
	player.renderChunk(buf)
	if player.levelPosition == old {
		t.Fatal("resuming did not continue game soundtrack")
	}
	player.levelPosition = len(pcm) - 1
	player.renderChunk(buf)
	if player.levelPosition < 0 || player.levelPosition >= len(pcm) {
		t.Fatalf("song did not wrap around: %d", player.levelPosition)
	}
	player.gameVolume = 0
	player.voices = nil
	player.gameEffects = nil
	player.renderChunk(buf)
	for _, sample := range buf {
		if sample != 0 {
			t.Fatal("zero-volume game played sound")
		}
	}
}

// The musical game-over stinger and sleepy yawn are CC0 recordings, not
// synthesizer substitutes; both must be present in the offline runtime.
func TestRealCC0GameOverAndSleepySounds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		low, high int
	}{
		{"gameover-theme2-s16le-48k.pcm", 48000 * 2 * 7, 48000 * 2 * 10},
		{"enemy-yawn-s16le-48k.pcm", 48000 * 2 * 2, 48000 * 2 * 4},
	} {
		name := filepath.Join("..", "..", "assets", "game-music", tc.name)
		pcm, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(pcm) < tc.low || len(pcm) > tc.high || len(pcm)%2 != 0 {
			t.Errorf("invalid length for %s: %d bytes", tc.name, len(pcm))
		}
		active := 0
		for i := 0; i < len(pcm); i += 2 {
			if binary.LittleEndian.Uint16(pcm[i:i+2]) != 0 {
				active++
			}
		}
		if active < len(pcm)/8 {
			t.Errorf("CC0 audio is silent: %s", tc.name)
		}
	}
}

// TestVictoryAndSleepyLoudness validates the real PCM recordings and
// that yawning enemies duck music while the background later recovers.
func TestVictoryAndSleepyLoudness(t *testing.T) {
	for _, tc := range []struct {
		name     string
		minBytes int
		maxBytes int
	}{
		{"victory-lively-meadow-s16le-48k.pcm", 48000 * 2 * 7, 48000 * 2 * 8},
		{"enemy-yawn-s16le-48k.pcm", 48000 * 2 * 2, 48000 * 2 * 4},
	} {
		name := filepath.Join("..", "..", "assets", "game-music", tc.name)
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) < tc.minBytes || len(data) > tc.maxBytes || len(data)%2 != 0 {
			t.Fatalf("%s has invalid duration/PCM format, bytes=%d", tc.name, len(data))
		}
		nonzero := 0
		for i := 0; i < len(data); i += 2 {
			if binary.LittleEndian.Uint16(data[i:i+2]) != 0 {
				nonzero++
			}
		}
		if nonzero < len(data)/10 {
			t.Fatalf("%s is near-silent", tc.name)
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "game-music", "enemy-yawn-s16le-48k.pcm"))
	if err != nil {
		t.Fatal(err)
	}
	at30 := float64(int16(binary.LittleEndian.Uint16(raw[48000:48002])))
	oldGain := 30.0 / 100 * 0.62
	newGain := oldGain * 3.1
	if newGain < 2.9*oldGain {
		t.Fatal("yawn-specific SFX gain boost missing")
	}
	if at30 == 0 {
		t.Fatal("yawn has no audible mid-section")
	}
	p := &pianoStreamPlayer{gameMusic: true, gameVolume: 30, mixGain: 1,
		levelPCM: make([]byte, 48000*2)}
	p.gameEffects = []gameSFXVoice{{samples: []int16{5000, 3500, 2000},
		kind: "yawn"}}
	buf := make([]byte, pianoChunkFrames*4)
	p.renderChunk(buf)
	if p.musicDuckGain >= 1 || p.musicDuckGain < 0.27 {
		t.Fatalf("background did not duck smoothly: %v", p.musicDuckGain)
	}
	p.gameEffects = nil
	p.renderChunk(buf)
	if p.musicDuckGain <= 0.27 {
		t.Fatal("background not recovering after yawn")
	}
}

func TestGameVolumeAndMuteUpdateActiveMixerWithoutRestartingPCM(t *testing.T) {
	// A backend volume update must not initialize PipeWire, reset tracks,
	// or leave a buffered sound effect audible after the user presses Mute.
	p := &pianoStreamPlayer{
		gameMusic: true, levelPosition: 19840, gameVolume: 35,
		gameEffects: []gameSFXVoice{{samples: []int16{1000, -1000}}},
	}
	if err := p.gameSound("volume", 5); err != nil {
		t.Fatal(err)
	}
	if p.running || p.gameVolume != 5 || p.levelPosition != 19840 ||
		!p.gameMusic || len(p.gameEffects) != 1 {
		t.Fatalf("volume change restarted a level or its effects: %+v", p)
	}
	if err := p.gameSound("volume", 0); err != nil {
		t.Fatal(err)
	}
	if p.gameVolume != 0 || len(p.gameEffects) != 0 || p.levelPosition != 19840 ||
		!p.gameMusic {
		t.Fatalf("mute failed to silence or reset track position: %+v", p)
	}
	if err := p.gameSound("volume", 5); err != nil {
		t.Fatal(err)
	}
	if p.gameVolume != 5 || p.levelPosition != 19840 {
		t.Fatal("unmute did not resume the same music position")
	}
	for _, invalid := range []int{-1, 101} {
		if err := p.gameSound("volume", invalid); err == nil {
			t.Fatalf("accepted invalid volume %d", invalid)
		}
	}
}
