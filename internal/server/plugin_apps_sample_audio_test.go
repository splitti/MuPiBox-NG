package server

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
)

func TestPluginAudioPCMPlaybackMixerLoopAndStop(t *testing.T) {
	const owner = "touch:test-pcm"
	p := &pianoStreamPlayer{
		pluginMusic: &pluginAudioVoice{owner: owner, pcm: []int16{1000, -1000}, level: 0.20, loop: true, expires: time.Now().Add(time.Minute)},
		pluginClips: []pluginAudioVoice{{owner: owner, pcm: []int16{2000, 2000}, level: 0.40}},
	}
	buf := make([]byte, pianoChunkFrames*4)
	if p.renderChunk(buf) {
		t.Fatal("active plugin audio closed stream")
	}
	// The initial gain fades in gently rather than jumping instantly to 1000.
	if got := int16(binary.LittleEndian.Uint16(buf[:2])); got < 0 || got > 500 {
		t.Fatalf("no click-free fade-in: %d", got)
	}
	if len(p.pluginClips) != 0 {
		t.Fatal("finished effect not removed")
	}
	if p.pluginMusic == nil || p.pluginMusic.position != len(p.pluginMusic.pcm) {
		t.Fatal("music loop position invalid")
	}
	p.stopPluginMusic(owner)
	if p.pluginMusic == nil || !p.pluginMusic.fadeOut {
		t.Fatal("music should fade out rather than click")
	}
	for i := 0; i < 50 && p.pluginMusic != nil; i++ {
		p.renderChunk(buf)
	}
	if p.pluginMusic != nil {
		t.Fatal("music fade never finished")
	}
	p.pluginClips = []pluginAudioVoice{{owner: "touch:other", pcm: []int16{100}, level: 0.10}}
	p.stopPluginAudio(owner)
	if len(p.pluginClips) != 1 {
		t.Fatal("other owner audio unexpectedly stopped")
	}
	p.stopPluginAudio("touch:other")
	if len(p.pluginClips) != 0 {
		t.Fatal("owner audio not stopped")
	}
}

func TestPluginAudioDecodeBoundedAndSandboxedAsset(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // Mixer-ready WAVs must also work without an external decoder.
	dir := t.TempDir()
	wav := filepath.Join(dir, "short.wav")
	pcm := make([]byte, 4800*2)
	for i := 0; i < 4800; i++ {
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(8000))
	}
	b := make([]byte, 44+len(pcm))
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+len(pcm)))
	copy(b[8:12], "WAVE")
	copy(b[12:16], "fmt ")
	binary.LittleEndian.PutUint32(b[16:20], 16)
	binary.LittleEndian.PutUint16(b[20:22], 1)
	binary.LittleEndian.PutUint16(b[22:24], 1)
	binary.LittleEndian.PutUint32(b[24:28], 48000)
	binary.LittleEndian.PutUint32(b[28:32], 96000)
	binary.LittleEndian.PutUint16(b[32:34], 2)
	binary.LittleEndian.PutUint16(b[34:36], 16)
	copy(b[36:40], "data")
	binary.LittleEndian.PutUint32(b[40:44], uint32(len(pcm)))
	copy(b[44:], pcm)
	if err := os.WriteFile(wav, b, 0600); err != nil {
		t.Fatal(err)
	}
	samples, err := decodePluginAudio(context.Background(), wav, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 4800 {
		t.Fatalf("got %d decoded samples", len(samples))
	}
	if samples[5] != 8000 {
		t.Fatalf("wrong PCM %d", samples[5])
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := decodePluginAudio(ctx, wav, false); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancelled read", err)
	}
	if _, handled, err := readMixerWAV(context.Background(), wav, len(pcm)-2, pluginAudioMaxAssetBytes); !handled || err == nil {
		t.Fatal("duration bound")
	}
	// A canonical music asset between the two published size limits can be
	// read without ffmpeg. Effects retain their tighter bound.
	long := make([]byte, pluginAudioMaxAssetBytes+1024)
	copy(long, b)
	binary.LittleEndian.PutUint32(long[4:], uint32(len(long)-8))
	binary.LittleEndian.PutUint32(long[40:], uint32(len(long)-44))
	music := filepath.Join(dir, "music.wav")
	if err := os.WriteFile(music, long, 0600); err != nil {
		t.Fatal(err)
	}
	decoded, err := decodePluginAudio(context.Background(), music, true)
	if err != nil || len(decoded) != (len(long)-44)/2 {
		t.Fatalf("bounded music: samples=%d err=%v", len(decoded), err)
	}
	if _, err := decodePluginAudio(context.Background(), music, false); err == nil {
		t.Fatal("accepted music-sized sample")
	}
	b[22] = 2
	if err := os.WriteFile(wav, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, handled, _ := readMixerWAV(context.Background(), wav, len(pcm), pluginAudioMaxAssetBytes); handled {
		t.Fatal("stereo must use normal decoder")
	}
	// Reject invalid paths and extensions before any external decoder starts.
	manager := &pluginapps.Manager{Root: dir}
	for _, bad := range []string{"../etc/passwd", "assets/../hi.wav", "assets/clip.html", "/tmp/sample.wav", "http://example.org/test.ogg"} {
		if _, err := pluginAudioAsset(manager, "community.audio", bad); err == nil {
			t.Fatalf("unsafe path accepted %q", bad)
		}
	}
}

func TestPluginAudioExpiredMusicAndVolumeBound(t *testing.T) {
	p := &pianoStreamPlayer{pluginMusic: &pluginAudioVoice{owner: "touch:old", pcm: []int16{1000}, level: 0.60, loop: true, expires: time.Now().Add(-time.Second)}}
	if p.renderChunk(make([]byte, pianoChunkFrames*4)) {
		t.Fatal("should remain idle briefly")
	}
	if p.pluginMusic != nil {
		t.Fatal("expired loop still playing")
	}
	if pluginNoteRelativeVolume(100, 40, 50) > 20 {
		t.Fatal("exceeded parental box volume")
	}
}

func TestPluginVolumeChangesWithoutRestartOrAbruptPCMJump(t *testing.T) {
	const owner = "touch:volume"
	pcm := make([]int16, 48000)
	for i := range pcm {
		pcm[i] = 14000
	}
	p := &pianoStreamPlayer{pluginMusic: &pluginAudioVoice{owner: owner, pcm: pcm, level: 0.20, loop: true, expires: time.Now().Add(time.Minute)}}
	buf := make([]byte, pianoChunkFrames*4)
	for i := 0; i < 8; i++ {
		p.renderChunk(buf)
	}
	position := p.pluginMusic.position
	if position <= 0 {
		t.Fatal("audio never advanced")
	}
	if ok := p.setPluginVolume(owner, 0.80, true); !ok {
		t.Fatal("music volume not applied")
	}
	if p.pluginMusic.position != position {
		t.Fatal("volume change incorrectly restarted music")
	}
	previous := int(int16(binary.LittleEndian.Uint16(buf[len(buf)-4 : len(buf)-2])))
	p.renderChunk(buf)
	after := int(int16(binary.LittleEndian.Uint16(buf[:2])))
	if gap := after - previous; gap > 250 || gap < -250 {
		t.Fatalf("volume jump clicked: %d", gap)
	}
	for i := 0; i < 12; i++ {
		p.renderChunk(buf)
	}
	increased := int(int16(binary.LittleEndian.Uint16(buf[len(buf)-4 : len(buf)-2])))
	if increased < previous*2 {
		t.Fatalf("volume did not increase: %d to %d", previous, increased)
	}
	if ok := p.setPluginVolume(owner, 0, true); !ok {
		t.Fatal("zero volume rejected")
	}
	for i := 0; i < 14; i++ {
		p.renderChunk(buf)
	}
	muted := int(int16(binary.LittleEndian.Uint16(buf[len(buf)-4 : len(buf)-2])))
	if muted > 100 {
		t.Fatalf("mute failed: %d", muted)
	}
	if p.pluginMusic == nil {
		t.Fatal("zero volume must not restart or remove music")
	}
	if ok := p.setPluginVolume("touch:other", 0.40, true); ok {
		t.Fatal("volume permission leaked across owners")
	}
}
