package server

import (
	"math"

	"mupibox/internal/store"
)

// boxMusicGainAt is the linear gain of box music at the given box volume.
// mpv applies the box volume with a cubic curve (internal/audio's volume
// test checks 60·log10(v/100) dB), so the loudest box music is
// (maximum/100)³ of full scale, not maximum/100.
func boxMusicGainAt(volume int) float64 {
	if volume <= 0 {
		return 0
	}
	if volume > 100 {
		volume = 100
	}
	v := float64(volume) / 100
	return v * v * v
}

// pluginAudioGain is the linear gain of app notes, chords, samples and app
// music on the shared PipeWire stream. It keeps the startup and maximum
// scaling of pluginNoteEffectiveVolume and pluginNoteRelativeVolume, with two
// limits on top:
//   - the effective output maximum, which includes the wired-headphone limit;
//   - never louder than box music at that maximum.
//
// Without them a linear percentage could exceed the box limits, for example a
// gain of 0.18 against 0.027 for music with wired headphones limited to 30.
// With the default limits (startup 30, maximum 60) the result is unchanged.
func pluginAudioGain(requested int, relative bool, settings store.BoxSettings) float64 {
	maximum := store.EffectiveOutputMaxVolume(settings)
	startup := min(settings.Audio.StartupVolume, maximum)
	volume := pluginNoteEffectiveVolume(requested, startup, maximum)
	if relative {
		volume = pluginNoteRelativeVolume(requested, startup, maximum)
	}
	return math.Min(float64(volume)/100, boxMusicGainAt(maximum))
}
