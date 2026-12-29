package server

import (
	"encoding/binary"
	"testing"
	"time"
)

func renderSamples(p *pianoStreamPlayer, chunks int) (out []int) {
	buf := make([]byte, pianoChunkFrames*4)
	for range chunks {
		p.renderChunk(buf)
		for i := 0; i < len(buf); i += 4 {
			out = append(out, int(int16(binary.LittleEndian.Uint16(buf[i:]))))
		}
	}
	return out
}

func largestStep(samples []int) (step int) {
	for i := 1; i < len(samples); i++ {
		step = max(step, samples[i]-samples[i-1], samples[i-1]-samples[i])
	}
	return step
}

func constant(value int16, n int) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = value
	}
	return out
}

// An effect starting or ending over app music must not make the music jump.
func TestEffectOverMusicDoesNotClick(t *testing.T) {
	music := &pluginAudioVoice{owner: "a", pcm: constant(12000, 48000), level: 1, gain: 1, loop: true, expires: time.Now().Add(time.Hour)}
	p := &pianoStreamPlayer{pluginMusic: music, mixGain: 1}
	samples := renderSamples(p, 5)
	p.pluginClips = []pluginAudioVoice{{owner: "a", pcm: constant(0, 2400), level: 1}}
	samples = append(samples, renderSamples(p, 15)...)
	if step := largestStep(samples); step > 40 {
		t.Fatalf("music jumps by %d", step)
	}
	if samples[0] != 12000 {
		t.Fatalf("no music: %d", samples[0])
	}
	if low := samples[5*pianoChunkFrames+2000]; low > 9000 {
		t.Fatalf("music does not step back: %d", low)
	}
}

// Loud sounds together are rounded off, not cut flat.
func TestLoudMixIsNotClippedFlat(t *testing.T) {
	ramp := make([]int16, 4800)
	for i := range ramp {
		ramp[i] = int16(15000 + i*3)
	}
	p := &pianoStreamPlayer{mixGain: 1, gameEffects: []gameSFXVoice{{samples: ramp}, {samples: ramp}}}
	samples := renderSamples(p, 10)
	for i := 1; i < 3000; i++ {
		if samples[i] < samples[i-1] || samples[i] >= 32767 {
			t.Fatalf("clipped at %d: %d", i, samples[i])
		}
	}
}

func TestLateTicksAreCaughtUp(t *testing.T) {
	written, total := 0, 0
	// Ticks arrive late: the clock moved by 1, 3, 1 and 5 chunks.
	for _, due := range []int{1, 4, 5, 10} {
		var n int
		n, written = pianoChunksDue(due, written)
		total += n
	}
	if total != 10 {
		t.Fatalf("lost sound: %d of 10 chunks", total)
	}
	if n, now := pianoChunksDue(500, written); n != pianoMaxCatchUp || now != 500 {
		t.Fatalf("after a stall: %d, %d", n, now)
	}
}
