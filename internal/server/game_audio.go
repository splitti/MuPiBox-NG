package server

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
)

// MuPi's original in-game 8-bit soundtrack and distinctive effects.
// Game effects and level music are original synthesized audio.
// The title-screen loop is a CC BY 4.0 Freesound recording, documented in
// LICENSES/mupi-game-menu-music-ccby.txt, mixed in the SAME PipeWire stream.
// Nonlinear control: at 10% the output is around 2% of full scale,
// allowing genuinely quiet listening on the Pi's small speakers.
func gameVolumeFromSlider(slider, ceiling int) int {
	if slider <= 0 {
		return 0
	}
	if slider > 100 {
		slider = 100
	}
	if ceiling <= 0 || ceiling > 100 {
		ceiling = 100
	}
	output := int(math.Round(100 * math.Pow(float64(slider)/100, 1.7)))
	if output < 1 {
		output = 1
	}
	if output > ceiling {
		output = ceiling
	}
	return output
}

type gameSFXVoice struct {
	samples []int16
	pos     int
	kind    string // identifies ducked sleepy sound in the mixer
}

var gameMelody = []string{
	"C5", "", "G4", "E4", "A4", "", "G4", "E4",
	"F4", "A4", "C5", "", "G4", "E4", "D4", "",
	"E4", "G4", "A4", "C5", "A4", "G4", "E4", "",
	"D4", "F4", "A4", "G4", "E4", "D4", "C4", "",
}

func (p *pianoStreamPlayer) scheduleGameBeat() {
	if !p.gameMusic || p.gamePaused || p.gameVolume <= 0 || len(p.levelPCM) > 0 {
		return
	}
	p.gameBeatFrames -= pianoChunkFrames
	if p.gameBeatFrames > 0 {
		return
	}
	p.gameBeatFrames = 12000 // 250ms, 8s looping melody
	step := p.gameBeat % len(gameMelody)
	p.gameBeat++
	if note := gameMelody[step]; note != "" {
		if v, err := newPianoVoice(note, "musicbox", int(float64(p.gameVolume)*0.48)); err == nil {
			p.voices = append(p.voices, v)
		}
	}
	// A quieter supporting harmony every second beat, using the same
	// bounded piano voices (no independent audio subprocesses).
	if step%4 == 0 {
		bass := []string{"C4", "F4", "A4", "G4", "E4", "A4", "D4", "G4"}[step/4]
		if v, err := newPianoVoice(bass, "marimba", int(float64(p.gameVolume)*0.23)); err == nil {
			p.voices = append(p.voices, v)
		}
	}
	if len(p.voices) > pianoMaxVoices {
		p.voices = p.voices[len(p.voices)-pianoMaxVoices:]
	}
}

// One self-contained sound effect waveform, with pitch motion and a slight
// harmonic edge for recognizable feedback on small speakers.
func synthGameEffect(kind string, volume int) ([]int16, error) {
	lengths := map[string]float64{
		"jump": 0.19, "hit": 0.43, "gameover": 1.28,
		"block": 0.18, "powerup": 0.88,
		"shield": 0.34, "note": 0.21, "clef": 0.80, "win": 0.90,
	}
	seconds, ok := lengths[kind]
	if !ok {
		return nil, errors.New("unknown game sound effect")
	}
	samples := make([]int16, int(seconds*pianoSampleRate))
	v := math.Min(100, math.Max(0, float64(volume))) / 100.0
	for i := range samples {
		t := float64(i) / pianoSampleRate
		phase := t / seconds
		freq := 440.0
		switch kind {
		case "jump":
			freq = 280 + 650*phase
		case "block":
			freq = 210 + 260*phase
		case "powerup":
			freq = []float64{523.25, 659.25, 783.99, 1046.5}[int(math.Min(3, math.Floor(phase*4)))]
		case "hit":
			freq = 390 - 315*phase
		case "shield":
			freq = 610 + 125*math.Sin(4*math.Pi*phase)
		case "note":
			freq = 880 + 100*phase
		case "clef":
			// Rare collectible: a distinct high, sparkling major-seventh
			// arpeggio rather than the ordinary victory/powerup melody.
			notes := []float64{659.26, 987.77, 1174.66, 1567.98, 2093.00}
			freq = notes[int(math.Min(4, math.Floor(phase*5)))]
		case "gameover":
			notes := []float64{392, 329.63, 261.63, 196}
			freq = notes[int(math.Min(3, math.Floor(phase*4)))]
		case "win":
			notes := []float64{523.25, 659.26, 783.99, 1046.5}
			freq = notes[int(math.Min(3, math.Floor(phase*4)))]
		}
		attack := math.Min(1, t/0.006)
		decay := math.Pow(1-phase, 1.05)
		if kind == "hit" {
			decay = math.Pow(1-phase, 0.68)
		}
		if kind == "gameover" {
			decay = math.Pow(1-phase, 0.35)
		}
		if kind == "jump" {
			decay = math.Pow(1-phase, 0.8)
		}
		if kind == "clef" {
			// Bell-like shimmer, soft entrance and long fading tail.
			attack = math.Min(1, t/0.026)
			decay = math.Pow(1-phase, 0.72)
		}
		tone := math.Sin(2 * math.Pi * freq * t)
		tone += 0.25 * math.Sin(2*math.Pi*freq*2.01*t)
		if kind == "hit" {
			// Deterministic crunchy percussion with no random library calls.
			n := math.Sin(float64(i)*119.4) * math.Sin(float64(i)*13.21)
			tone = tone*0.64 + n*0.32*(1-phase)
		}
		if kind == "gameover" {
			tone += 0.25 * math.Sin(2*math.Pi*(freq/2)*t)
		}
		if kind == "clef" {
			// Quiet octave overtone differentiates it from regular note pickups.
			tone = 0.68*tone + 0.19*math.Sin(2*math.Pi*freq*2*t)
		}
		val := tone * attack * decay * 0.24 * v
		samples[i] = int16(math.Max(-0.95, math.Min(0.95, val)) * 32767)
	}
	return samples, nil
}

// menuTrackPath resolves the allowlisted asset relative to the running
// release binary, not the process working directory. Supports current/
// release symlinks on DietPi and will never fetch from the Internet.
func menuTrackPath(executable string) string {
	return filepath.Join(filepath.Dir(executable), "..", "assets", "game-music", "menu-719854-s16le-24k.pcm")
}

// gameTrackPath resolves the original CC0 full-length Loop Town track from
// the release without relying on a decoder or an Internet connection.
func gameTrackPath(executable string) string {
	return filepath.Join(filepath.Dir(executable), "..", "assets", "game-music", "level-looptown-s16le-24k.pcm")
}

func readGameTrack() ([]byte, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(gameTrackPath(executable))
	if err != nil {
		return nil, err
	}
	if len(data) < 48000 || len(data)%2 != 0 {
		return nil, errors.New("invalid Loop Town game PCM")
	}
	return data, nil
}

func readMenuTrack() ([]byte, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(menuTrackPath(executable))
	if err != nil {
		return nil, err
	}
	if len(data) < 48000 || len(data)%2 != 0 {
		return nil, errors.New("invalid MuPi menu music PCM")
	}
	return data, nil
}

// Output is 48kHz. The licensed, 24kHz mono PCM is linearly interpolated
// for every other output frame. The fade at both ends produces a click-free
// loop while using under 3 MB RAM on the Raspberry Pi.
func loopPCMFrame(pcm []byte, position *int, volume int, gain float64) int16 {
	if len(pcm) < 4 || volume <= 0 {
		return 0
	}
	if *position >= len(pcm) {
		*position = 0
	}
	offset := (*position / 2) * 2
	first := int16(binary.LittleEndian.Uint16(pcm[offset : offset+2]))
	value := float64(first)
	if *position%2 == 1 {
		next := offset + 2
		if next >= len(pcm) {
			next = 0
		}
		second := int16(binary.LittleEndian.Uint16(pcm[next : next+2]))
		value = (value + float64(second)) / 2
	}
	*position++
	return int16(value * float64(volume) / 100 * gain)
}
func (p *pianoStreamPlayer) menuSample() int16 {
	if !p.menuMusic {
		return 0
	}
	return loopPCMFrame(p.menuPCM, &p.menuPosition, p.gameVolume, 0.38)
}
func (p *pianoStreamPlayer) levelSample() int16 {
	if !p.gameMusic || p.gamePaused {
		return 0
	}
	return loopPCMFrame(p.levelPCM, &p.levelPosition, p.gameVolume, 0.36)
}

// CC0 samples are predecoded as mono PCM at the mixer's native 48kHz
// sample rate: no subprocess, decoding or network use in the audio loop.
func readCC0GameEffect(name string, volume int) ([]int16, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(executable), "..", "assets", "game-music", name)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 48000 || len(raw)%2 != 0 {
		return nil, errors.New("invalid CC0 game effect PCM")
	}
	result := make([]int16, len(raw)/2)
	gain := float64(volume) / 100 * 0.62
	if name == "enemy-yawn-s16le-48k.pcm" {
		// The recorded yawn is much quieter than the Loop Town backing.
		// Boost only this sound, never the general game volume.
		gain *= 3.1
	}
	for i := range result {
		sample := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
		result[i] = int16(float64(sample) * gain)
	}
	return result, nil
}

func (p *pianoStreamPlayer) gameSound(action string, volume int) error {
	if volume < 0 || volume > 100 {
		return errors.New("volume must be 0..100")
	}
	if action == "stop" || (action == "menu" && volume == 0) {
		p.stop()
		return nil
	}
	// Volume/mute changes must affect an already running loop immediately,
	// without re-opening PipeWire or resetting the original music position.
	// A muted game must not leave buffered notes/effects audible either.
	if action == "volume" {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.gameVolume = volume
		if volume == 0 {
			p.voices = nil
			p.gameEffects = nil
		}
		return nil
	}
	var cc0FX []int16
	if action == "gameover" || action == "yawn" || action == "win" {
		name := "gameover-theme2-s16le-48k.pcm"
		if action == "win" {
			name = "victory-lively-meadow-s16le-48k.pcm"
		}
		if action == "yawn" {
			name = "enemy-yawn-s16le-48k.pcm"
		}
		var err error
		cc0FX, err = readCC0GameEffect(name, volume)
		if err != nil {
			return err
		}
	}
	// "resume" normally continues the level track in memory. A muted title
	// menu stops the stream and drops that track; reload it so the level
	// does not fall back to the synthesized beep melody.
	needTrack := action == "start"
	if action == "resume" {
		p.mu.Lock()
		needTrack = len(p.levelPCM) == 0
		p.mu.Unlock()
	}
	var gameplayPCM []byte
	if needTrack {
		var err error
		gameplayPCM, err = readGameTrack()
		if err != nil {
			return err
		}
	}
	var titlePCM []byte
	if action == "menu" {
		// Reuse the running audio stream and its playback position on
		// volume changes; no HTTP/FFmpeg processing on the Raspberry Pi.
		p.mu.Lock()
		titlePCM = p.menuPCM
		p.mu.Unlock()
		if len(titlePCM) == 0 {
			var err error
			titlePCM, err = readMenuTrack()
			if err != nil {
				return err
			}
		}
	}
	// Preheat the shared PipeWire stream before starting playback. This also
	// removes the latency spike from the first collision / jump.
	if err := p.prepare(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.applyGameSoundLocked(action, volume, cc0FX, gameplayPCM, titlePCM)
}

// applyGameSoundLocked switches the mixer state for one game sound action.
// The caller holds p.mu and has already loaded the PCM the action needs.
func (p *pianoStreamPlayer) applyGameSoundLocked(action string, volume int, cc0FX []int16, gameplayPCM, titlePCM []byte) error {
	switch action {
	case "menu":
		if !p.menuMusic {
			p.menuPosition = 0
		}
		p.menuPCM = titlePCM
		// Preserve the active level track and sample position across
		// controller loss; BeginAdventure uses resume on reconnection.
		p.menuMusic = true
		p.gameMusic = false
		p.gamePaused = false
		p.voices = nil
		p.gameEffects = nil
		p.gameVolume = volume
	case "start":
		p.menuMusic = false
		p.menuPCM = nil
		p.menuPosition = 0
		p.levelPCM = gameplayPCM
		p.levelPosition = 0
		p.gameMusic = true
		p.gamePaused = false
		p.gameVolume = volume
		p.gameBeat = 0
		p.gameBeatFrames = 0
		p.gameEffects = nil
		p.voices = nil
	case "pause":
		// Silence everything that belongs to the running scene, including
		// a sleepy yawn or other effect that is still playing.
		p.gamePaused = true
		p.voices = nil
		p.gameEffects = nil
	case "resume":
		p.menuMusic = false
		p.menuPCM = nil
		if len(p.levelPCM) == 0 && len(gameplayPCM) > 0 {
			p.levelPCM = gameplayPCM
			p.levelPosition = 0
		}
		p.gameMusic = true
		p.gamePaused = false
	case "gameover":
		p.menuMusic = false
		p.gameMusic = false
		p.voices = nil
		p.gameEffects = []gameSFXVoice{{samples: cc0FX, kind: "gameover"}}
	case "win":
		// Replace Loop Town with the genuine 7.5s victory fanfare and
		// let it play through the final celebration and results overlay.
		p.menuMusic = false
		p.gameMusic = false
		p.voices = nil
		p.gameEffects = []gameSFXVoice{{samples: cc0FX, kind: "win"}}
	case "yawn":
		if len(p.gameEffects) >= 8 {
			p.gameEffects = p.gameEffects[1:]
		}
		p.gameEffects = append(p.gameEffects, gameSFXVoice{samples: cc0FX, kind: "yawn"})
	case "jump", "hit", "shield", "note", "clef", "block", "powerup":
		samples, _ := synthGameEffect(action, volume)
		if len(p.gameEffects) >= 8 {
			p.gameEffects = p.gameEffects[1:]
		}
		p.gameEffects = append(p.gameEffects, gameSFXVoice{samples: samples})
	default:
		return errors.New("unsupported game sound action")
	}
	return nil
}
