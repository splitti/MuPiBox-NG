package server

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
)

// A bounded, mono PCM16 WAV can be combined with the cached Piper sentence
// before playback: no second mpv startup and no separate audio sink handoff.
type pluginPCMVoice struct {
	rate uint32
	pcm  []byte
}

func readPluginPCMVoice(path string, maxBytes int64) (pluginPCMVoice, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return pluginPCMVoice{}, err
	}
	if !stat.Mode().IsRegular() || stat.Size() < 44 || stat.Size() > maxBytes {
		return pluginPCMVoice{}, errors.New("invalid PCM WAV size")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return pluginPCMVoice{}, err
	}
	if string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return pluginPCMVoice{}, errors.New("not RIFF/WAVE")
	}
	var rate uint32
	var format, channels, bits uint16
	var samples []byte
	for off := 12; off+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[off+4:]))
		start := off + 8
		if size < 0 || start+size > len(data) {
			return pluginPCMVoice{}, errors.New("truncated WAV chunk")
		}
		switch string(data[off : off+4]) {
		case "fmt ":
			if size < 16 {
				return pluginPCMVoice{}, errors.New("missing WAV format")
			}
			format = binary.LittleEndian.Uint16(data[start:])
			channels = binary.LittleEndian.Uint16(data[start+2:])
			rate = binary.LittleEndian.Uint32(data[start+4:])
			bits = binary.LittleEndian.Uint16(data[start+14:])
		case "data":
			samples = data[start : start+size]
		}
		off = start + size + size%2
	}
	if format != 1 || channels != 1 || bits != 16 || rate < 8000 || rate > 96000 ||
		len(samples) < 2 || len(samples)%2 != 0 {
		return pluginPCMVoice{}, errors.New("unsupported WAV PCM format")
	}
	return pluginPCMVoice{rate: rate, pcm: samples}, nil
}

func composePluginSpeechAndClip(speechFile, clipFile string) (string, error) {
	voice, err := readPluginPCMVoice(speechFile, 16<<20)
	if err != nil {
		return "", err
	}
	clip, err := readPluginPCMVoice(clipFile, 2<<20)
	if err != nil {
		return "", err
	}
	if voice.rate != clip.rate {
		return "", errors.New("WAV sample-rate mismatch")
	}

	// Leave 80 ms after the last audible frame, then a short 25 ms pause.
	skipFrames := int(pluginTTSTrailingSilenceSeconds(speechFile) * float64(voice.rate))
	if skipFrames > len(voice.pcm)/2 {
		skipFrames = len(voice.pcm) / 2
	}
	spoken := voice.pcm[:len(voice.pcm)-skipFrames*2]
	pauseBytes := int(voice.rate/40) * 2
	pcmSize := len(spoken) + pauseBytes + len(clip.pcm)
	if pcmSize > 20<<20 {
		return "", errors.New("composed WAV too large")
	}

	header := make([]byte, 44)
	copy(header[:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:], uint32(pcmSize+36))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], voice.rate)
	binary.LittleEndian.PutUint32(header[28:], voice.rate*2)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(pcmSize))

	// Only a private temporary file; no changes to shared voice cache or app.
	file, err := os.CreateTemp("", "mupibox-plugin-followup-*.wav")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return "", err
	}
	for _, part := range [][]byte{header, spoken, make([]byte, pauseBytes), clip.pcm} {
		if _, err := file.Write(part); err != nil {
			return fail(err)
		}
	}
	if err := file.Close(); err != nil {
		return fail(err)
	}
	return file.Name(), nil
}

func pluginClipAssetPath(raw string) error {
	if len(raw) < len("assets/x.wav") || len(raw) > 180 ||
		!strings.HasPrefix(raw, "assets/") || !strings.HasSuffix(raw, ".wav") {
		return errors.New("after_clip must name a bundled assets/*.wav file")
	}
	return nil
}
