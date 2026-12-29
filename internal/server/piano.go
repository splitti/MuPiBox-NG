package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	pianoSampleRate  = 48000
	pianoChunkFrames = 480 // 10 ms at 48 kHz; gives the Pi enough scheduling headroom to avoid underruns.
	pianoMaxVoices   = 12
	// A stream that has been silent this long is closed (pw-cat exits, the
	// 100 Hz render ticker stops). The next note or /api/piano/prepare reopens
	// it; the UI normally stops it explicitly when the app is left.
	pianoIdleChunks = 60 * pianoSampleRate / pianoChunkFrames
)

var pianoNoteMIDI = map[string]int{
	"C4": 60, "C#4": 61, "D4": 62, "D#4": 63, "E4": 64, "F4": 65,
	"F#4": 66, "G4": 67, "G#4": 68, "A4": 69, "A#4": 70, "B4": 71, "C5": 72,
}

var pianoInstruments = map[string]bool{
	"piano": true, "epiano": true, "glockenspiel": true,
	"xylophone": true, "marimba": true, "musicbox": true, "harp": true,
}

type pianoOscillator struct {
	sinValue  float64
	cosValue  float64
	sinStep   float64
	cosStep   float64
	amplitude float64
}

func newPianoOscillator(frequency, multiplier, amplitude float64) pianoOscillator {
	step := 2 * math.Pi * frequency * multiplier / pianoSampleRate
	return pianoOscillator{
		cosValue:  1,
		sinStep:   math.Sin(step),
		cosStep:   math.Cos(step),
		amplitude: amplitude,
	}
}

func (o *pianoOscillator) sampleAndAdvance() float64 {
	value := o.sinValue * o.amplitude
	nextSin := o.sinValue*o.cosStep + o.cosValue*o.sinStep
	nextCos := o.cosValue*o.cosStep - o.sinValue*o.sinStep
	o.sinValue = nextSin
	o.cosValue = nextCos
	return value
}

type pianoActiveVoice struct {
	oscillators   []pianoOscillator
	position      int
	totalSamples  int
	attackSamples int
	releaseStart  int
	decay         float64
	decayStep     float64
	level         float64 // linear 0..1, already limited by the caller
	instrument    string
}

func newPianoVoice(note, instrument string, volume int) (pianoActiveVoice, error) {
	if volume < 0 || volume > 100 {
		return pianoActiveVoice{}, fmt.Errorf("piano volume must be 0..100")
	}
	return newPianoVoiceGain(note, instrument, float64(volume)/100)
}

// newPianoVoiceGain takes a linear gain so that low box limits keep their
// resolution instead of rounding to whole percent.
func newPianoVoiceGain(note, instrument string, gain float64) (pianoActiveVoice, error) {
	midi, ok := pianoNoteMIDI[note]
	if !ok {
		return pianoActiveVoice{}, fmt.Errorf("unsupported piano note %q", note)
	}
	if !pianoInstruments[instrument] {
		return pianoActiveVoice{}, fmt.Errorf("unsupported piano instrument %q", instrument)
	}
	if math.IsNaN(gain) || gain < 0 || gain > 1 {
		return pianoActiveVoice{}, fmt.Errorf("piano gain must be 0..1")
	}

	frequency := 440.0 * math.Pow(2, float64(midi-69)/12.0)
	duration := 1.25
	releaseSeconds := 0.16
	voice := pianoActiveVoice{
		decay:      1,
		decayStep:  1,
		level:      gain,
		instrument: instrument,
	}

	switch instrument {
	case "epiano":
		duration = 1.05
		releaseSeconds = 0.12
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.005))
		voice.decayStep = math.Exp(-3.8 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.70),
			newPianoOscillator(frequency, 2, 0.18),
			newPianoOscillator(frequency, 3.01, 0.08),
		}
	case "glockenspiel":
		duration = 0.82
		releaseSeconds = 0.08
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.002))
		voice.decayStep = math.Exp(-5.2 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.52),
			newPianoOscillator(frequency, 2.76, 0.24),
			newPianoOscillator(frequency, 5.40, 0.11),
			newPianoOscillator(frequency, 8.93, 0.05),
		}
	case "xylophone":
		duration = 0.58
		releaseSeconds = 0.06
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.0015))
		voice.decayStep = math.Exp(-7.1 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.58),
			newPianoOscillator(frequency, 3.93, 0.22),
			newPianoOscillator(frequency, 6.80, 0.08),
		}
	case "marimba":
		duration = 0.78
		releaseSeconds = 0.08
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.002))
		voice.decayStep = math.Exp(-5.7 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.68),
			newPianoOscillator(frequency, 2.98, 0.17),
			newPianoOscillator(frequency, 5.92, 0.06),
		}
	case "musicbox":
		duration = 0.92
		releaseSeconds = 0.08
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.0015))
		voice.decayStep = math.Exp(-4.8 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.47),
			newPianoOscillator(frequency, 4.02, 0.25),
			newPianoOscillator(frequency, 7.12, 0.10),
		}
	case "harp":
		duration = 1.08
		releaseSeconds = 0.12
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.003))
		voice.decayStep = math.Exp(-4.0 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.62),
			newPianoOscillator(frequency, 2, 0.19),
			newPianoOscillator(frequency, 3, 0.10),
			newPianoOscillator(frequency, 4, 0.04),
		}
	default:
		voice.attackSamples = int(math.Round(float64(pianoSampleRate) * 0.008))
		voice.decayStep = math.Exp(-3.0 / pianoSampleRate)
		voice.oscillators = []pianoOscillator{
			newPianoOscillator(frequency, 1, 0.64),
			newPianoOscillator(frequency, 2, 0.22),
			newPianoOscillator(frequency, 3, 0.09),
			newPianoOscillator(frequency, 4, 0.025),
		}
	}
	voice.totalSamples = int(math.Round(float64(pianoSampleRate) * duration))
	voice.releaseStart = voice.totalSamples - int(math.Round(float64(pianoSampleRate)*releaseSeconds))
	if voice.attackSamples < 1 {
		voice.attackSamples = 1
	}
	return voice, nil
}

func (v *pianoActiveVoice) nextSample() (int16, bool) {
	if v.position >= v.totalSamples {
		return 0, false
	}

	attack := math.Min(1, float64(v.position)/float64(v.attackSamples))
	release := 1.0
	if v.position > v.releaseStart {
		release = math.Max(0, float64(v.totalSamples-v.position)/float64(v.totalSamples-v.releaseStart))
	}

	wave := 0.0
	for i := range v.oscillators {
		wave += v.oscillators[i].sampleAndAdvance()
	}

	envelope := attack * release
	if v.decayStep < 1 {
		envelope *= v.decay
		v.decay *= v.decayStep
	}
	value := math.Max(-1, math.Min(1, wave*envelope*0.68))
	value *= v.level
	v.position++
	return int16(value * 32767), v.position < v.totalSamples
}

type pianoStreamPlayer struct {
	mu             sync.Mutex
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	cancel         context.CancelFunc
	done           chan struct{}
	running        bool
	voices         []pianoActiveVoice
	gameEffects    []gameSFXVoice
	pluginClips    []pluginAudioVoice
	pluginMusic    *pluginAudioVoice
	musicDuckGain  float64 // smoothed background attenuation during enemy yawn
	clipDuckGain   float64 // smoothed attenuation of app music under app effects
	menuMusic      bool
	menuPCM        []byte // mono signed 16-bit LE / 24 kHz, provided offline
	menuPosition   int    // output frames at 48 kHz (two per input sample)
	levelPCM       []byte // Loop Town: CC0, full offline game track
	levelPosition  int
	gameMusic      bool
	gamePaused     bool
	gameVolume     int
	gameBeat       int
	gameBeatFrames int
	mixGain        float64
	idle           int // consecutive silent chunks
	// boxMuted reports a box volume of zero. App sound, game sound and
	// piano notes share this stream; at volume zero it carries silence,
	// like mpv for box music. nil in tests without a Controller.
	boxMuted func() bool
}

// The stream asks for the box volume about every 100 ms, not every chunk.
const pianoMuteCheckChunks = 10

type pianoMuteGate struct {
	check func() bool
	left  int
	muted bool
}

func (g *pianoMuteGate) silent() bool {
	if g == nil || g.check == nil {
		return false
	}
	if g.left <= 0 {
		g.muted = g.check()
		g.left = pianoMuteCheckChunks
	}
	g.left--
	return g.muted
}

// boxVolumeIsZero reads only the Controller, never the settings database,
// because the app and game sound stream asks about every 100 ms.
func (a *API) boxVolumeIsZero() bool {
	if a == nil || a.Player == nil {
		return false
	}
	volume, _ := a.Player.VolumeLevels()
	return volume <= 0
}

func (a *API) pianoEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Services.Piano.Enabled
}

func (a *API) pianoItemsForRow(row HomeRowConfig) []HomeItem {
	// The independently packaged learning app replaces the legacy launcher
	// only after installation and activation. Keep existing boxes usable until
	// their owner installs the replacement; shared audio synthesis stays here.
	if a.communityAppsEnabled() {
		if app, err := pluginAppManager().Lookup("community.mupi-klavier"); err == nil && app.Enabled {
			return []HomeItem{}
		}
	}
	if !a.pianoEnabled() {
		return []HomeItem{}
	}
	subtitles := map[string]string{
		"de": "Spielen & lernen",
		"en": "Play & learn",
		"nl": "Spelen & leren",
		"fr": "Jouer & apprendre",
		"es": "Jugar y aprender",
		"it": "Gioca e impara",
		"sv": "Spela och lär",
	}
	language := strings.ToLower(strings.TrimSpace(a.boxLanguage()))
	subtitle := subtitles[language]
	if subtitle == "" {
		subtitle = subtitles["en"]
	}
	return []HomeItem{{
		ID:           "piano-" + row.ID,
		Kind:         "piano-app",
		Title:        "Piano",
		Subtitle:     subtitle,
		Cover:        "/piano-cover.png",
		Provider:     "piano",
		Capabilities: CapabilitiesForKind("piano-app"),
	}}
}

func synthPianoPCM(note, instrument string) ([]int16, error) {
	voice, err := newPianoVoice(note, instrument, 100)
	if err != nil {
		return nil, err
	}
	pcm := make([]int16, voice.totalSamples)
	for i := range pcm {
		sample, _ := voice.nextSample()
		pcm[i] = sample
	}
	return pcm, nil
}

func synthPianoSample(note, instrument string) ([]byte, error) {
	samples, err := synthPianoPCM(note, instrument)
	if err != nil {
		return nil, err
	}
	dataBytes := len(samples) * 2
	data := make([]byte, 44+dataBytes)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(36+dataBytes))
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], pianoSampleRate)
	binary.LittleEndian.PutUint32(data[28:32], pianoSampleRate*2)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], uint32(dataBytes))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(data[44+i*2:], uint16(sample))
	}
	return data, nil
}

func pianoStreamCommand(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "pw-cat",
		"--playback",
		"--raw",
		"--rate=48000",
		"--channels=2",
		"--channel-map=stereo",
		"--format=s16",
		// A smaller buffer crackles as soon as the CPU is busy (measured on a Pi 4).
		"--latency=60ms",
		"--target=mupibox_audio_bus",
		"-",
	)
}

func (p *pianoStreamPlayer) prepare() error {
	return p.ensureStarted()
}

func (p *pianoStreamPlayer) ensureStarted() error {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := pianoStreamCommand(ctx)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		p.mu.Unlock()
		cancel()
		return err
	}
	if err = cmd.Start(); err != nil {
		p.mu.Unlock()
		cancel()
		return err
	}

	done := make(chan struct{})
	p.cmd = cmd
	p.stdin = stdin
	p.cancel = cancel
	p.done = done
	p.running = true
	p.voices = nil
	p.gameEffects = nil
	p.pluginClips = nil
	p.pluginMusic = nil
	p.menuMusic = false
	p.menuPCM = nil
	p.menuPosition = 0
	p.levelPCM = nil
	p.levelPosition = 0
	p.gameMusic = false
	p.gamePaused = false
	p.gameVolume = 0
	p.gameBeat = 0
	p.gameBeatFrames = 0
	p.mixGain = 1
	p.clipDuckGain = 1
	p.idle = 0
	p.mu.Unlock()

	go p.renderLoop(ctx, cmd, stdin, cancel, done)
	return nil
}

func (p *pianoStreamPlayer) renderLoop(ctx context.Context, cmd *exec.Cmd, stdin io.WriteCloser, cancel context.CancelFunc, done chan struct{}) {
	defer close(done)
	defer cancel()
	defer stdin.Close()

	interval := time.Duration(pianoChunkFrames) * time.Second / time.Duration(pianoSampleRate)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	buf := make([]byte, pianoChunkFrames*4) // signed 16-bit stereo
	p.mu.Lock()
	mute := &pianoMuteGate{check: p.boxMuted}
	p.mu.Unlock()

	// A late tick is not lost: whatever is due by the clock gets written. Each
	// missing chunk would be a gap in the sound.
	start := time.Now()
	written := 0
	for {
		select {
		case <-ctx.Done():
			p.finishProcess(cmd)
			return
		case <-ticker.C:
			var chunks int
			chunks, written = pianoChunksDue(int(time.Since(start)/interval), written)
			for range chunks {
				if p.nextChunk(buf, mute) {
					cancel()
					p.finishProcess(cmd)
					return
				}
				if _, err := stdin.Write(buf); err != nil {
					p.finishProcess(cmd)
					return
				}
			}
		}
	}
}

// pianoMaxCatchUp bounds what is written at once after a stall (80 ms); older
// sound is dropped instead of delaying everything after it.
const pianoMaxCatchUp = 8

// pianoChunksDue says how many chunks to write now and the new count.
func pianoChunksDue(due, written int) (int, int) {
	missing := due - written
	if missing <= 0 {
		return 0, written
	}
	return min(missing, pianoMaxCatchUp), due
}

func (p *pianoStreamPlayer) finishProcess(cmd *exec.Cmd) {
	_ = cmd.Wait()
	p.mu.Lock()
	if p.cmd == cmd {
		p.cmd = nil
		p.stdin = nil
		p.cancel = nil
		p.running = false
		p.voices = nil
		p.menuMusic = false
		p.menuPCM = nil
		p.menuPosition = 0
		p.levelPCM = nil
		p.levelPosition = 0
		p.gameEffects = nil
		p.pluginClips = nil
		p.pluginMusic = nil
		p.gameMusic = false
		p.gamePaused = false
		p.mixGain = 1
	}
	p.mu.Unlock()
}

// nextChunk renders the next chunk and silences it at box volume zero. The
// voices keep advancing, so sound continues in place once the volume rises.
func (p *pianoStreamPlayer) nextChunk(buf []byte, mute *pianoMuteGate) bool {
	finished := p.renderChunk(buf)
	if mute.silent() {
		clear(buf)
	}
	return finished
}

// renderChunk mixes the next chunk into buf and reports whether the stream has
// been silent long enough to be closed.
func (p *pianoStreamPlayer) renderChunk(buf []byte) bool {
	for i := range buf {
		buf[i] = 0
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.scheduleGameBeat()
	if p.pluginMusic != nil && time.Now().After(p.pluginMusic.expires) {
		p.pluginMusic = nil
	}
	if len(p.voices) == 0 && len(p.gameEffects) == 0 && len(p.pluginClips) == 0 && p.pluginMusic == nil && !p.menuMusic && !(p.gameMusic && !p.gamePaused && len(p.levelPCM) > 0) {
		// Reset during silence; the next single note can start at full gain
		// without an audible step because there is no signal here.
		p.mixGain = 1
		p.idle++
		if p.idle >= pianoIdleChunks && !p.gameMusic {
			// Mark the stream closed under the same lock play() uses, so a note
			// arriving right now reopens a fresh stream instead of being lost.
			p.running = false
			return true
		}
		return false
	}
	p.idle = 0

	targetGain := 1.0
	if len(p.voices) > 1 {
		// Changing the gain instantly whenever a voice starts or ends creates
		// an audible step ("click") in the waveform. Keep enough headroom for
		// chords, but glide to the new gain over roughly 15 ms instead.
		targetGain = 1 / math.Sqrt(float64(len(p.voices)))
	}
	if p.mixGain <= 0 || p.mixGain > 1 {
		p.mixGain = 1
	}
	gainSmoothing := 1 - math.Exp(-1/(float64(pianoSampleRate)*0.015))
	yawnActive := false
	for i := range p.gameEffects {
		if p.gameEffects[i].kind == "yawn" && p.gameEffects[i].pos < len(p.gameEffects[i].samples) {
			yawnActive = true
			break
		}
	}
	targetMusicGain := 1.0
	if yawnActive {
		targetMusicGain = 0.27
	}
	if p.musicDuckGain <= 0 || p.musicDuckGain > 1 {
		p.musicDuckGain = 1
	}
	duckSmooth := 1 - math.Exp(-1/(float64(pianoSampleRate)*0.045))
	for frame := 0; frame < pianoChunkFrames; frame++ {
		var mixed int32
		for i := range p.voices {
			sample, _ := p.voices[i].nextSample()
			mixed += int32(sample)
		}
		for i := range p.gameEffects {
			v := &p.gameEffects[i]
			if v.pos < len(v.samples) {
				mixed += int32(v.samples[v.pos])
				v.pos++
			}
		}
		if p.menuMusic {
			mixed += int32(p.menuSample())
		}
		mixed += p.mixPluginAudio()
		p.musicDuckGain += (targetMusicGain - p.musicDuckGain) * duckSmooth
		if p.gameMusic && !p.gamePaused && len(p.levelPCM) > 0 {
			mixed += int32(float64(p.levelSample()) * p.musicDuckGain)
		}
		p.mixGain += (targetGain - p.mixGain) * gainSmoothing
		mixed = int32(float64(mixed) * p.mixGain)
		sample := uint16(int16(softLimit(mixed)))
		offset := frame * 4
		binary.LittleEndian.PutUint16(buf[offset:offset+2], sample)
		binary.LittleEndian.PutUint16(buf[offset+2:offset+4], sample)
	}

	active := p.voices[:0]
	for _, voice := range p.voices {
		if voice.position < voice.totalSamples {
			active = append(active, voice)
		}
	}
	p.voices = active
	activeFx := p.gameEffects[:0]
	for _, v := range p.gameEffects {
		if v.pos < len(v.samples) {
			activeFx = append(activeFx, v)
		}
	}
	p.gameEffects = activeFx
	p.prunePluginAudio()
	return false
}

func (p *pianoStreamPlayer) play(note, instrument string, volume int) error {
	if volume < 0 || volume > 100 {
		return fmt.Errorf("piano volume must be 0..100")
	}
	return p.playGain(note, instrument, float64(volume)/100)
}

func (p *pianoStreamPlayer) playGain(note, instrument string, gain float64) error {
	voice, err := newPianoVoiceGain(note, instrument, gain)
	if err != nil {
		return err
	}
	if err = p.prepare(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return errors.New("piano audio stream is not running")
	}
	if len(p.voices) >= pianoMaxVoices {
		p.voices = p.voices[len(p.voices)-pianoMaxVoices+1:]
	}
	p.voices = append(p.voices, voice)
	return nil
}

func (p *pianoStreamPlayer) stop() {
	p.mu.Lock()
	cancel := p.cancel
	done := p.done
	p.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (a *API) pianoPlayer() *pianoStreamPlayer {
	a.pianoMu.Lock()
	defer a.pianoMu.Unlock()
	if a.pianoAudio == nil {
		a.pianoAudio = &pianoStreamPlayer{boxMuted: a.boxVolumeIsZero}
	}
	return a.pianoAudio
}

func (a *API) stopPiano() {
	a.pianoMu.Lock()
	player := a.pianoAudio
	a.pianoMu.Unlock()
	if player != nil {
		player.stop()
	}
}

func (a *API) registerPianoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/piano/prepare", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("piano is local-only"))
			return
		}
		if !a.pianoEnabled() {
			problem(w, http.StatusConflict, errors.New("piano service is disabled"))
			return
		}
		if err := a.pianoPlayer().prepare(); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/piano/stop", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("piano is local-only"))
			return
		}
		a.stopPiano()
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/piano/note", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("piano is local-only"))
			return
		}
		if !a.pianoEnabled() {
			problem(w, http.StatusConflict, errors.New("piano service is disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("piano"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		var input struct {
			Note       string `json:"note"`
			Instrument string `json:"instrument"`
			Volume     int    `json:"volume"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		input.Note = strings.ToUpper(strings.TrimSpace(input.Note))
		input.Instrument = strings.ToLower(strings.TrimSpace(input.Instrument))
		if input.Instrument == "" {
			input.Instrument = "piano"
		}
		if _, ok := pianoNoteMIDI[input.Note]; !ok {
			problem(w, http.StatusBadRequest, errors.New("unsupported piano note"))
			return
		}
		if !pianoInstruments[input.Instrument] {
			problem(w, http.StatusBadRequest, errors.New("unsupported piano instrument"))
			return
		}
		if input.Volume < 0 || input.Volume > 100 {
			problem(w, http.StatusBadRequest, errors.New("piano volume must be 0..100"))
			return
		}
		if input.Volume == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		maxVolume := settings.Audio.MaxVolume
		if maxVolume <= 0 || maxVolume > 100 {
			maxVolume = 100
		}
		actualVolume := (input.Volume*maxVolume + 50) / 100
		if err = a.pianoPlayer().play(input.Note, input.Instrument, actualVolume); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{
			"playing": true, "note": input.Note, "instrument": input.Instrument,
		})
	})
}
