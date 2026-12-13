//go:build ignore

// Export 48 kHz mono WAV effects for the Community SDK. The first seven
// effects retain sample parity with the original game's synthGameEffect.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

const sampleRate = 48000

var lengths = map[string]float64{
	"jump": 0.19, "hit": 0.43, "block": 0.18, "powerup": 0.88,
	"shield": 0.34, "note": 0.21, "clef": 0.80,
	"updraft": 0.72, "drum": 0.34, "snap": 0.15,
	"splash": 0.32, "owl": 0.52,
	"worm": 0.44, "cactus": 0.28,
}
var names = []string{"jump", "hit", "block", "powerup", "shield", "note", "clef", "updraft", "drum", "snap", "splash", "owl", "worm", "cactus"}

func synth(kind string) ([]int16, error) {
	seconds, ok := lengths[kind]
	if !ok {
		return nil, fmt.Errorf("unknown effect %q", kind)
	}
	switch kind {
	case "updraft", "drum", "snap", "splash", "owl", "worm", "cactus":
		return synthScenery(kind, seconds), nil
	}
	out := make([]int16, int(seconds*sampleRate))
	for i := range out {
		t := float64(i) / sampleRate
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
			freq = []float64{659.26, 987.77, 1174.66, 1567.98, 2093.00}[int(math.Min(4, math.Floor(phase*5)))]
		}
		attack := math.Min(1, t/0.006)
		decay := math.Pow(1-phase, 1.05)
		if kind == "hit" {
			decay = math.Pow(1-phase, 0.68)
		}
		if kind == "jump" {
			decay = math.Pow(1-phase, 0.8)
		}
		if kind == "clef" {
			attack = math.Min(1, t/0.026)
			decay = math.Pow(1-phase, 0.72)
		}
		tone := math.Sin(2 * math.Pi * freq * t)
		tone += 0.25 * math.Sin(2*math.Pi*freq*2.01*t)
		if kind == "hit" {
			n := math.Sin(float64(i)*119.4) * math.Sin(float64(i)*13.21)
			tone = tone*0.64 + n*0.32*(1-phase)
		}
		if kind == "clef" {
			tone = 0.68*tone + 0.19*math.Sin(2*math.Pi*freq*2*t)
		}
		value := tone * attack * decay * 0.24
		out[i] = int16(math.Max(-0.95, math.Min(0.95, value)) * 32767)
	}
	return out, nil
}
func synthScenery(kind string, seconds float64) []int16 {
	out := make([]int16, int(seconds*sampleRate))
	var phase, air float64
	noiseSeed := uint32(9)
	for i := range out {
		t := float64(i) / sampleRate
		noiseSeed = noiseSeed*1664525 + 1013904223
		noise := float64(noiseSeed>>16)/32768 - 1
		air += .14 * (noise - air)
		var sample float64
		switch kind {
		case "updraft":
			// A low brass slide with an airy, filtered breath under the harmonics.
			hz := 88 + 19*(1-math.Exp(-7*t)) + 1.1*math.Sin(2*math.Pi*5.2*t)
			phase += 2 * math.Pi * hz / sampleRate
			attack := math.Min(1, t/.085)
			tail := math.Min(1, (seconds-t)/.16)
			brass := .48*math.Sin(phase) + .28*math.Sin(2*phase) +
				.16*math.Sin(3*phase) + .07*math.Sin(4*phase) + .03*math.Sin(5*phase)
			sample = .36 * attack * tail * (brass + .92*air)
		case "drum":
			// Add a mid-range membrane harmonic for the box speaker.
			hz := 82 + 91*math.Exp(-t/.041)
			phase += 2 * math.Pi * hz / sampleRate
			membrane := .60*math.Sin(phase)*math.Exp(-t/.12) +
				.29*math.Sin(2.07*phase)*math.Exp(-t/.061)
			beater := (.65*air + .31*noise) * math.Exp(-t/.024)
			sample = .69 * math.Min(1, t/.002) * math.Min(1, (seconds-t)/.043) *
				(membrane + beater)
		case "snap":
			// The crisp mouth strike carries into a shorter leaf rattle.
			knock := math.Sin(2*math.Pi*278*t) * math.Exp(-t/.027)
			clap := (.74*noise + .32*knock) * math.Exp(-t/.019)
			rattle := air * math.Sin(math.Pi*t/seconds) * math.Exp(-t/.057)
			sample = .71 * math.Min(1, t/.002) * (clap + rattle)
		case "splash":
			// A rounded water pop followed by a short spray.
			phase += 2 * math.Pi * (245 - 175*t/seconds) / sampleRate
			pop := math.Sin(phase) * math.Exp(-t/.053)
			spray := (noise - air) * math.Exp(-t/.077)
			sample = .44 * math.Min(1, t/.004) * (.63*pop + .39*spray)
		case "owl":
			// Short rounded hoot with a soft descending edge.
			phase += 2 * math.Pi * (690 - 398*t/seconds + 18*math.Sin(7*math.Pi*t)) / sampleRate
			shape := math.Min(1, t/.028) * math.Pow(1-t/seconds, 1.35)
			sample = .35 * shape * (.64*math.Sin(phase) + .25*math.Sin(2*phase) + .14*air)
		case "worm":
			// Rough grains give way to a short rising growl.
			phase += 2 * math.Pi * (93 + 101*t/seconds) / sampleRate
			growl := .55*math.Sin(phase) + .31*math.Sin(2.19*phase)
			shape := math.Min(1, t/.038) * math.Pow(1-t/seconds, 1.3)
			sample = .55 * shape * (growl + .9*air + .18*noise)
		case "cactus":
			// Pop at the muzzle, followed by the needle's dry hiss.
			phase += 2 * math.Pi * (470 - 305*t/seconds) / sampleRate
			pop := (.57*math.Sin(phase) + .57*air) * math.Exp(-t/.025)
			hiss := (noise - air) * math.Exp(-t/.064) * math.Min(1, t/.03)
			sample = .61 * math.Min(1, t/.002) * (pop + .64*hiss)

		}
		out[i] = int16(math.Max(-.95, math.Min(.95, sample)) * 32767)
	}
	return out
}

func encodeWAV(samples []int16) ([]byte, error) {
	var b bytes.Buffer
	payload := uint32(len(samples) * 2)
	b.WriteString("RIFF")
	if err := binary.Write(&b, binary.LittleEndian, payload+36); err != nil {
		return nil, err
	}
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(sampleRate),
		uint32(sampleRate * 2), uint16(2), uint16(16)} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			return nil, err
		}
	}
	b.WriteString("data")
	if err := binary.Write(&b, binary.LittleEndian, payload); err != nil {
		return nil, err
	}
	if err := binary.Write(&b, binary.LittleEndian, samples); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func main() {
	dest := flag.String("out", "", "staging assets/audio directory")
	flag.Parse()
	if *dest == "" {
		fmt.Fprintln(os.Stderr, "-out is required")
		os.Exit(2)
	}
	if err := os.MkdirAll(*dest, 0700); err != nil {
		panic(err)
	}
	for _, kind := range names {
		data, err := synth(kind)
		if err != nil {
			panic(err)
		}
		wav, err := encodeWAV(data)
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(*dest, "fx-"+kind+".wav"), wav, 0600); err != nil {
			panic(err)
		}
	}
}
