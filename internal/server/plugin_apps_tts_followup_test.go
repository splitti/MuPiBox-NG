package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestPluginSpeechComposesSameStreamWithInstantFollowup(t *testing.T) {
	voice := piperTailFixture(t, 900, 500)
	laugh := piperTailFixture(t, 1000, 0)
	path, err := composePluginSpeechAndClip(voice, laugh)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	combined, err := readPluginPCMVoice(path, 20<<20)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := readPluginPCMVoice(voice, 16<<20)
	c, _ := readPluginPCMVoice(laugh, 2<<20)
	if combined.rate != 16000 {
		t.Fatalf("unexpected PCM rate %d", combined.rate)
	}
	if len(combined.pcm) >= len(v.pcm)+len(c.pcm) {
		t.Fatalf("trailing silence not trimmed: %d", len(combined.pcm))
	}
	if len(combined.pcm) <= len(v.pcm)-16000*2/2+len(c.pcm) {
		t.Fatalf("too much silence trimmed: %d", len(combined.pcm))
	}
	start := len(combined.pcm) - len(c.pcm)
	for i := range c.pcm {
		if combined.pcm[start+i] != c.pcm[i] {
			t.Fatalf("inline laugh sample %d changed", i)
		}
	}
}

func TestPluginSpeechComposedClipRejectsUnsafeAssets(t *testing.T) {
	for _, bad := range []string{"", "../voice.wav", "assets/track.mp3", "https://example.com/voice.wav", "assets/notwav", "/tmp/clip.wav"} {
		if err := pluginClipAssetPath(bad); err == nil {
			t.Errorf("accepted nonlocal/non-WAV after_clip %q", bad)
		}
	}
	if err := pluginClipAssetPath("assets/laugh.wav"); err != nil {
		t.Fatal(err)
	}
	voice := piperTailFixture(t, 900, 100)
	badClip := piperTailFixture(t, 1000, 0)
	b, err := os.ReadFile(badClip)
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(b[24:], 22050)
	binary.LittleEndian.PutUint32(b[28:], 22050*2)
	mismatch := filepath.Join(t.TempDir(), "mismatch.wav")
	if err := os.WriteFile(mismatch, b, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := composePluginSpeechAndClip(voice, mismatch); err == nil {
		_ = os.Remove(output)
		t.Fatal("mismatched sample rates must fall back to normal TTS")
	}
}
