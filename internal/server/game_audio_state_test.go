package server

import "testing"

func TestGamePauseSilencesRunningEffects(t *testing.T) {
	p := &pianoStreamPlayer{gameMusic: true, levelPCM: make([]byte, 48000)}
	p.gameEffects = []gameSFXVoice{{samples: make([]int16, 9600), kind: "yawn"}}
	if err := p.applyGameSoundLocked("pause", 40, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !p.gamePaused || len(p.gameEffects) != 0 || len(p.voices) != 0 {
		t.Fatalf("pause must silence effects and voices: paused=%v fx=%d voices=%d", p.gamePaused, len(p.gameEffects), len(p.voices))
	}
}

func TestGameResumeKeepsTrackPositionOrRestoresDroppedTrack(t *testing.T) {
	level := make([]byte, 48000)
	p := &pianoStreamPlayer{gameMusic: true, gamePaused: true, levelPCM: level, levelPosition: 1234}
	if err := p.applyGameSoundLocked("resume", 40, nil, make([]byte, 96000), nil); err != nil {
		t.Fatal(err)
	}
	if len(p.levelPCM) != len(level) || p.levelPosition != 1234 || p.gamePaused {
		t.Fatalf("resume must continue the loaded track: len=%d pos=%d", len(p.levelPCM), p.levelPosition)
	}
	// A muted title menu stops the stream, which drops the level track.
	dropped := &pianoStreamPlayer{}
	reloaded := make([]byte, 96000)
	if err := dropped.applyGameSoundLocked("resume", 40, nil, reloaded, nil); err != nil {
		t.Fatal(err)
	}
	if len(dropped.levelPCM) != len(reloaded) || !dropped.gameMusic {
		t.Fatalf("resume after a stopped stream must restore the level track, got %d bytes", len(dropped.levelPCM))
	}
}
