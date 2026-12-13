package audioanalysis

import (
	"context"
	"encoding/binary"
	"math"
	"testing"
	"time"
)

// putFrame writes one stereo float32 frame (the capture format).
func putFrame(raw []byte, i int, v float64) {
	off := i * channels * bytesPerSample
	binary.LittleEndian.PutUint32(raw[off:off+4], math.Float32bits(float32(v)))
	binary.LittleEndian.PutUint32(raw[off+4:off+8], math.Float32bits(float32(v)))
}

func pcmBlock(freq, amplitude float64) []byte {
	raw := make([]byte, blockFrames*channels*bytesPerSample)
	for i := 0; i < blockFrames; i++ {
		putFrame(raw, i, amplitude*math.Sin(2*math.Pi*freq*float64(i)/sampleRate))
	}
	return raw
}

func TestAnalyzerSilence(t *testing.T) {
	a := New()
	a.processPCMBlock(make([]byte, blockFrames*channels*bytesPerSample))
	s := a.Snapshot()
	if !s.Available {
		t.Fatal("processed block must be available")
	}
	if s.RMS != 0 || s.Peak != 0 {
		t.Fatalf("silence levels rms=%v peak=%v", s.RMS, s.Peak)
	}
	for i, v := range s.Bands {
		if v != 0 {
			t.Fatalf("silence band %d=%v", i, v)
		}
	}
}

func TestAnalyzerTracksOneKHzTone(t *testing.T) {
	a := New()
	for i := 0; i < 4; i++ {
		a.processPCMBlock(pcmBlock(1000, 0.7))
	}
	s := a.Snapshot()
	if s.RMS < 0.45 || s.Peak < 0.68 || s.Peak > visualCeiling+1e-9 {
		t.Fatalf("tone should produce a strong but non-pinned visual level: rms=%v peak=%v", s.RMS, s.Peak)
	}
	maxIndex := 0
	for i := 1; i < len(s.Bands); i++ {
		if s.Bands[i] > s.Bands[maxIndex] {
			maxIndex = i
		}
	}
	if maxIndex < 5 || maxIndex > 7 {
		t.Fatalf("1kHz tone strongest band=%d (%v), want near 1kHz center", maxIndex, bandCenters[maxIndex])
	}
}

func pcmMultiToneBlock(freqs []float64, amplitude float64) []byte {
	raw := make([]byte, blockFrames*channels*bytesPerSample)
	for i := 0; i < blockFrames; i++ {
		var sample float64
		for h, freq := range freqs {
			sample += amplitude / float64(h+1) * math.Sin(2*math.Pi*freq*float64(i)/sampleRate)
		}
		putFrame(raw, i, math.Max(-0.95, math.Min(0.95, sample)))
	}
	return raw
}

func spectrumCentroid(bands []float64) float64 {
	var weighted, total float64
	for i, value := range bands {
		weighted += bandCenters[i] * value
		total += value
	}
	if total == 0 {
		return 0
	}
	return weighted / total
}

func TestAnalyzerDistinguishesSpeechLikePitchRanges(t *testing.T) {
	lowVoice := New()
	highVoice := New()
	for i := 0; i < 6; i++ {
		lowVoice.processPCMBlock(pcmMultiToneBlock([]float64{120, 240, 360, 720}, 0.32))
		highVoice.processPCMBlock(pcmMultiToneBlock([]float64{220, 440, 660, 1320}, 0.32))
	}
	low := spectrumCentroid(lowVoice.Snapshot().Bands)
	high := spectrumCentroid(highVoice.Snapshot().Bands)
	if high <= low*1.35 {
		t.Fatalf("speech-like spectra should visibly separate: low centroid=%.1fHz high centroid=%.1fHz", low, high)
	}
}

func TestAnalyzerNormalizesListeningVolume(t *testing.T) {
	quiet := New()
	loud := New()
	for i := 0; i < 10; i++ {
		quiet.processPCMBlock(pcmBlock(1000, 0.05))
		loud.processPCMBlock(pcmBlock(1000, 0.80))
	}
	qs := quiet.Snapshot()
	ls := loud.Snapshot()

	// The listening level differs by 24 dB, but the visual response should
	// converge to essentially the same height. Keep a little tolerance for
	// attack/release smoothing.
	if math.Abs(qs.Peak-ls.Peak) > 0.08 {
		t.Fatalf("volume normalization peak differs too much: quiet=%v loud=%v", qs.Peak, ls.Peak)
	}
	if math.Abs(qs.Bands[6]-ls.Bands[6]) > 0.10 {
		t.Fatalf("volume normalization 1kHz band differs too much: quiet=%v loud=%v", qs.Bands[6], ls.Bands[6])
	}
	if qs.Bands[6] > visualCeiling+1e-9 || ls.Bands[6] > visualCeiling+1e-9 {
		t.Fatalf("normalized visualizer must retain headroom: quiet=%v loud=%v ceiling=%v", qs.Bands[6], ls.Bands[6], visualCeiling)
	}
}

func TestAnalyzerRetainsVisualHeadroom(t *testing.T) {
	a := New()
	for i := 0; i < 8; i++ {
		a.processPCMBlock(pcmBlock(1000, 0.98))
	}
	s := a.Snapshot()
	if s.Peak >= 0.95 {
		t.Fatalf("peak should retain visible headroom, got %v", s.Peak)
	}
	if s.Bands[6] >= 0.95 {
		t.Fatalf("spectrum should retain visible headroom, got %v", s.Bands[6])
	}
}

func TestSnapshotBecomesUnavailableWhenStale(t *testing.T) {
	a := New()
	s := a.Snapshot()
	if s.Available || s.AgeMS != -1 {
		t.Fatalf("fresh analyzer without PCM = %+v", s)
	}
}

func TestSnapshotMarksDemandAndWakesRunner(t *testing.T) {
	a := New()
	if a.demanded() {
		t.Fatal("analyzer must start idle")
	}
	a.Snapshot()
	if !a.demanded() {
		t.Fatal("Snapshot must register demand")
	}
	select {
	case <-a.wake:
	default:
		t.Fatal("Snapshot must wake an idle runner")
	}
	a.demandAt.Store(time.Now().Add(-2 * demandTTL).UnixNano())
	if a.demanded() {
		t.Fatal("demand must expire after demandTTL")
	}
}

func TestRunStaysIdleWithoutDemand(t *testing.T) {
	a := New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle Run did not stop on context cancel")
	}
}

// At a few percent box volume the bus carries about -75 dBFS (box .110,
// 7 %): the visualizer must move like at full volume.
func TestAnalyzerShowsMusicAtVeryLowVolume(t *testing.T) {
	quiet := New()
	loud := New()
	for i := 0; i < 20; i++ {
		quiet.processPCMBlock(pcmBlock(1000, 0.0002)) // about -74 dBFS
		loud.processPCMBlock(pcmBlock(1000, 0.80))
	}
	qs, ls := quiet.Snapshot(), loud.Snapshot()
	if math.Abs(qs.Bands[6]-ls.Bands[6]) > 0.10 || qs.Bands[6] < 0.5 {
		t.Fatalf("1 kHz band at -74 dBFS %v, at -2 dBFS %v", qs.Bands[6], ls.Bands[6])
	}
}
