package audioanalysis

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sampleRate  = 48000
	channels    = 2
	blockFrames = 2048

	// The visualizer must show the music, not the user's listening volume.
	// Normalize the incoming bus signal to a conservative reference envelope
	// and retain headroom for real musical peaks/transients. A reference peak
	// of 72% maps to roughly 78% visual height; brief overshoots may reach the
	// 92% visual ceiling but never pin every frame to the top edge.
	agcReferencePeak = 0.72
	visualReference  = 0.78
	visualCeiling    = 0.92
	// Spotify and mpv apply the box volume before the bus, so at a few
	// percent the bus carries about -75 dBFS (measured on box .110 at 7 %).
	// The capture is float32 (16 bit left 6 steps there) and the gain may
	// reach 100 dB, so the visualizer moves the same at any volume.
	agcSilenceFloor = 3e-6 // about -110 dBFS: quieter is a pause, the gain is kept
	agcMinGain      = 0.10
	agcMaxGain      = 1e5
	bytesPerSample  = 4 // float32

	// The capture pipeline only runs while somebody polls Snapshot. The touch
	// UI polls every 100 ms while a visualizer is visible; once polling stops
	// for demandTTL, pw-record and the FFT are shut down instead of burning CPU
	// (and a pw-link process every linkCheckBlocks) on an idle Pi.
	demandTTL       = 4 * time.Second
	linkCheckBlocks = 70 // ~3 s at 43 ms per block

	// A capture that hangs while its links are negotiated keeps the whole
	// audio bus waiting: the player shows "playing", but nothing is audible.
	// Only ending the process releases the bus. A block normally arrives
	// every 43 ms, the first one within a second after the start.
	firstBlockTimeout = 5 * time.Second
	nextBlockTimeout  = 3 * time.Second

	// Another hanging capture would silence the bus again, so the pause
	// before the next attempt doubles each time.
	minStallPause = 10 * time.Second
	maxStallPause = 5 * time.Minute
)

var (
	errAnalyzerIdle    = errors.New("audio analysis idle")
	errAnalyzerStalled = errors.New("audio capture delivers no data")
)

var bandCenters = [...]float64{63, 100, 160, 250, 400, 630, 1000, 1600, 2500, 4000, 6300, 8000, 10000, 12500, 14000, 16000}

type Snapshot struct {
	Available bool      `json:"available"`
	RMS       float64   `json:"rms"`
	Peak      float64   `json:"peak"`
	Transient float64   `json:"transient"`
	Bands     []float64 `json:"bands"`
	Waveform  []float64 `json:"waveform"`
	AgeMS     int64     `json:"age_ms"`
	Source    string    `json:"source"`
}

type Analyzer struct {
	mu        sync.RWMutex
	latest    Snapshot
	updatedAt time.Time
	prevBands [len(bandCenters)]float64
	prevRMS   float64
	agcGain   float64
	demandAt  atomic.Int64 // unix nanos of the last Snapshot call
	wake      chan struct{}
	window    [blockFrames]float64

	firstBlock time.Duration // see firstBlockTimeout
	nextBlock  time.Duration // see nextBlockTimeout
	stallPause time.Duration // pause after the next stall; Run only

	// Reused FFT workspace. Keeping this in the Analyzer avoids allocating
	// ~32 KiB every ~43 ms on small Pis while still measuring real frequency
	// ranges rather than isolated center-frequency probes.
	fftReal   [blockFrames]float64
	fftImag   [blockFrames]float64
	bandBinLo [len(bandCenters)]int
	bandBinHi [len(bandCenters)]int
}

func New() *Analyzer {
	a := &Analyzer{
		wake: make(chan struct{}, 1), firstBlock: firstBlockTimeout,
		nextBlock: nextBlockTimeout, stallPause: minStallPause,
	}
	for i := range a.window {
		a.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(blockFrames-1))
	}
	a.initBandBins()
	a.latest = Snapshot{
		Bands:    make([]float64, len(bandCenters)),
		Waveform: make([]float64, 32),
		Source:   "pipewire-bus",
	}
	return a
}

func (a *Analyzer) demanded() bool {
	at := a.demandAt.Load()
	return at != 0 && time.Since(time.Unix(0, at)) < demandTTL
}

func (a *Analyzer) Snapshot() Snapshot {
	a.demandAt.Store(time.Now().UnixNano())
	select {
	case a.wake <- struct{}{}:
	default:
	}
	a.mu.RLock()
	s := a.latest
	updated := a.updatedAt
	s.Bands = append([]float64(nil), s.Bands...)
	s.Waveform = append([]float64(nil), s.Waveform...)
	a.mu.RUnlock()
	if updated.IsZero() {
		s.Available = false
		s.AgeMS = -1
		return s
	}
	s.AgeMS = time.Since(updated).Milliseconds()
	if s.AgeMS > 750 {
		s.Available = false
	}
	return s
}

func (a *Analyzer) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if !a.demanded() {
			select {
			case <-ctx.Done():
				return
			case <-a.wake:
			}
			continue
		}
		err := a.runOnce(ctx)
		a.markUnavailable()
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, errAnalyzerIdle) {
			pause := 800 * time.Millisecond
			if errors.Is(err, errAnalyzerStalled) {
				pause = a.stallPause
				a.stallPause = min(2*a.stallPause, maxStallPause)
				log.Printf("audio analysis: %v, ended it to free the audio bus; next attempt in %s", err, pause)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
		}
	}
}

func (a *Analyzer) runOnce(parent context.Context) error {
	// Every block rearms the timer. When it expires, the context kills the
	// capture and a pw-link that hangs along with it.
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var stalled atomic.Bool
	timer := time.AfterFunc(a.firstBlock, func() {
		stalled.Store(true)
		cancel()
	})
	defer timer.Stop()
	err := a.capture(ctx, func() { timer.Reset(a.nextBlock) })
	if stalled.Load() && parent.Err() == nil {
		return errAnalyzerStalled
	}
	return err
}

func (a *Analyzer) capture(ctx context.Context, received func()) error {
	cmd := exec.CommandContext(ctx,
		"pw-record",
		"-a",
		"--target", "0",
		"-P", "{ node.name=mupibox_analyzer media.name=MuPiBox-Analyzer }",
		"--format", "f32",
		"--rate", "48000",
		"--channels", "2",
		"-",
	)
	cmd.Env = pipeWireEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}

	if err = linkAnalyzer(ctx); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}

	buf := make([]byte, blockFrames*channels*bytesPerSample)
	blocks := 0
	for {
		if _, err = io.ReadFull(stdout, buf); err != nil {
			_ = cmd.Wait()
			return err
		}
		if !a.demanded() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errAnalyzerIdle
		}
		received()
		a.processPCMBlock(buf)
		blocks++
		if blocks == linkCheckBlocks {
			a.stallPause = minStallPause // this capture works
		}
		// Recreate explicit monitor links after a PipeWire bus restart/output
		// switch. pw-record itself stays alive when its source node disappears,
		// so without this check it would otherwise keep delivering silence.
		if blocks%linkCheckBlocks == 0 {
			_ = ensureAnalyzerLinks(ctx)
		}
	}
}

func pipeWireEnv() []string {
	env := os.Environ()
	env = append(env,
		"XDG_RUNTIME_DIR=/run/mupibox-pipewire",
		"PIPEWIRE_RUNTIME_DIR=/run/mupibox-pipewire",
	)
	return env
}

func analyzerLinksPresent(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "pw-link", "-l")
	cmd.Env = pipeWireEnv()
	raw, err := cmd.Output()
	if err != nil {
		return false
	}
	text := string(raw)
	return strings.Contains(text, "mupibox_audio_bus:monitor_FL") &&
		strings.Contains(text, "|-> mupibox_analyzer:input_FL") &&
		strings.Contains(text, "mupibox_audio_bus:monitor_FR") &&
		strings.Contains(text, "|-> mupibox_analyzer:input_FR")
}

func ensureAnalyzerLinks(ctx context.Context) error {
	if analyzerLinksPresent(ctx) {
		return nil
	}
	var lastErr error
	for _, pair := range [][2]string{
		{"mupibox_audio_bus:monitor_FL", "mupibox_analyzer:input_FL"},
		{"mupibox_audio_bus:monitor_FR", "mupibox_analyzer:input_FR"},
	} {
		cmd := exec.CommandContext(ctx, "pw-link", pair[0], pair[1])
		cmd.Env = pipeWireEnv()
		if raw, err := cmd.CombinedOutput(); err != nil {
			// A link can race another ensure pass. Treat "already exists" as
			// success once the graph confirms both channel links below.
			lastErr = errors.New(strings.TrimSpace(string(raw)))
		}
	}
	if analyzerLinksPresent(ctx) {
		return nil
	}
	if lastErr == nil || lastErr.Error() == "" {
		lastErr = errors.New("PipeWire analyzer ports were not available")
	}
	return lastErr
}

func linkAnalyzer(ctx context.Context) error {
	var lastErr error
	for i := 0; i < 25; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := ensureAnalyzerLinks(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("PipeWire analyzer ports were not available")
	}
	return lastErr
}

func (a *Analyzer) markUnavailable() {
	a.mu.Lock()
	a.latest.Available = false
	a.mu.Unlock()
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func visualNormalize(amplitude float64) float64 {
	if amplitude <= 0 {
		return 0
	}
	v := amplitude / agcReferencePeak * visualReference
	if v > visualCeiling {
		return visualCeiling
	}
	return clamp01(v)
}

func clamp(v, low, high float64) float64 {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func (a *Analyzer) initBandBins() {
	for i, center := range bandCenters {
		var low, high float64
		if i == 0 {
			low = center / math.Sqrt(bandCenters[i+1]/center)
		} else {
			low = math.Sqrt(bandCenters[i-1] * center)
		}
		if i == len(bandCenters)-1 {
			high = center * math.Sqrt(center/bandCenters[i-1])
		} else {
			high = math.Sqrt(center * bandCenters[i+1])
		}
		lowBin := int(math.Ceil(low * blockFrames / sampleRate))
		highBin := int(math.Floor(high * blockFrames / sampleRate))
		if lowBin < 1 {
			lowBin = 1
		}
		if highBin > blockFrames/2-1 {
			highBin = blockFrames/2 - 1
		}
		if highBin < lowBin {
			highBin = lowBin
		}
		a.bandBinLo[i] = lowBin
		a.bandBinHi[i] = highBin
	}
}

// spectrumBands performs one in-place radix-2 FFT and integrates the actual
// energy inside each logarithmic band. The previous Goertzel implementation
// sampled only the exact center frequency of each band; speech harmonics and
// formants that landed between those points could therefore look much more
// uniform than they really were. Range integration makes male/female voices,
// speech vs. music and bass/treble content visibly distinct.
func (a *Analyzer) spectrumBands(mono []float64) []float64 {
	for i := 0; i < blockFrames; i++ {
		a.fftReal[i] = mono[i] * a.window[i]
		a.fftImag[i] = 0
	}

	// In-place bit-reversal permutation.
	j := 0
	for i := 1; i < blockFrames; i++ {
		bit := blockFrames >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a.fftReal[i], a.fftReal[j] = a.fftReal[j], a.fftReal[i]
			a.fftImag[i], a.fftImag[j] = a.fftImag[j], a.fftImag[i]
		}
	}

	for length := 2; length <= blockFrames; length <<= 1 {
		half := length >> 1
		angle := -2 * math.Pi / float64(length)
		stepR, stepI := math.Cos(angle), math.Sin(angle)
		for base := 0; base < blockFrames; base += length {
			wr, wi := 1.0, 0.0
			for off := 0; off < half; off++ {
				even := base + off
				odd := even + half
				vr := a.fftReal[odd]*wr - a.fftImag[odd]*wi
				vi := a.fftReal[odd]*wi + a.fftImag[odd]*wr
				ur, ui := a.fftReal[even], a.fftImag[even]
				a.fftReal[even], a.fftImag[even] = ur+vr, ui+vi
				a.fftReal[odd], a.fftImag[odd] = ur-vr, ui-vi
				nwr := wr*stepR - wi*stepI
				wi = wr*stepI + wi*stepR
				wr = nwr
			}
		}
	}

	bands := make([]float64, len(bandCenters))
	const hannEnergyCalibration = 0.82
	for b := range bandCenters {
		var sumSq float64
		for bin := a.bandBinLo[b]; bin <= a.bandBinHi[b]; bin++ {
			// Hann coherent-gain compensation; this gives a one-sided sine
			// amplitude near 1.0 before energy from neighboring bins is combined.
			amp := 4 * math.Hypot(a.fftReal[bin], a.fftImag[bin]) / blockFrames
			sumSq += amp * amp
		}
		v := visualNormalize(math.Sqrt(sumSq) * hannEnergyCalibration)
		prev := a.prevBands[b]
		// Fast attack and substantially quicker release than the first
		// implementation: speech consonants/formants should visibly move the
		// spectrum instead of leaving a broad wall hanging for several frames.
		if v >= prev {
			v = prev*0.10 + v*0.90
		} else {
			v = prev*0.55 + v*0.45
		}
		bands[b] = clamp01(v)
		a.prevBands[b] = bands[b]
	}
	return bands
}

func (a *Analyzer) updateAGCGain(peak float64) float64 {
	// Digital zero contains no information to normalize. Keep the previous
	// gain across pauses/silence so the first returning sample does not have
	// to relearn the listening-volume compensation from scratch.
	if peak <= agcSilenceFloor {
		if a.agcGain == 0 {
			return 1
		}
		return a.agcGain
	}

	desired := clamp(agcReferencePeak/peak, agcMinGain, agcMaxGain)
	if a.agcGain == 0 {
		a.agcGain = desired
		return a.agcGain
	}

	// Reduce gain quickly when the input gets louder, increase it somewhat
	// more gently when it gets quieter. That keeps musical dynamics visible
	// while a user volume change converges within a few analysis frames.
	if desired < a.agcGain {
		a.agcGain = a.agcGain*0.35 + desired*0.65
	} else {
		a.agcGain = a.agcGain*0.72 + desired*0.28
	}
	a.agcGain = clamp(a.agcGain, agcMinGain, agcMaxGain)
	return a.agcGain
}

func (a *Analyzer) processPCMBlock(raw []byte) {
	if len(raw) < blockFrames*channels*bytesPerSample {
		return
	}
	mono := make([]float64, blockFrames)
	var rawPeak float64
	for i := 0; i < blockFrames; i++ {
		off := i * channels * bytesPerSample
		l := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4])))
		r := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+4 : off+8])))
		v := (l + r) * 0.5
		mono[i] = v
		if av := math.Abs(v); av > rawPeak {
			rawPeak = av
		}
	}

	gain := a.updateAGCGain(rawPeak)
	var sumSquares, peak float64
	for i := range mono {
		mono[i] = clamp(mono[i]*gain, -1, 1)
		v := mono[i]
		sumSquares += v * v
		if av := math.Abs(v); av > peak {
			peak = av
		}
	}
	rms := math.Sqrt(sumSquares / blockFrames)
	rmsN := visualNormalize(rms)
	peakN := visualNormalize(peak)

	bands := a.spectrumBands(mono)
	transient := clamp01((rmsN - a.prevRMS) * 5.0)
	a.prevRMS = a.prevRMS*0.65 + rmsN*0.35

	waveform := make([]float64, 32)
	waveScale := visualReference / agcReferencePeak
	for i := range waveform {
		index := i * (blockFrames - 1) / (len(waveform) - 1)
		waveform[i] = clamp(mono[index]*waveScale, -visualCeiling, visualCeiling)
	}

	a.mu.Lock()
	a.latest = Snapshot{
		Available: true,
		RMS:       rmsN,
		Peak:      peakN,
		Transient: transient,
		Bands:     bands,
		Waveform:  waveform,
		Source:    "pipewire-bus",
	}
	a.updatedAt = time.Now()
	a.mu.Unlock()
}
