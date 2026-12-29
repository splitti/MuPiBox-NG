package server

import (
	"context"
	"errors"
	"time"
)

// nameClip is the spoken name that plays right now, together with what it
// paused. A newer name takes both over.
type nameClip struct {
	stop         chan struct{}
	interruption ttsPlaybackInterruption
}

// playNameClip speaks the name of a cover, a category or the clock. A newer
// one replaces the running one; paused music comes back after the last.
func (a *API) playNameClip(path string, keepMusic bool) error {
	if a.NewAudioBackend == nil {
		return errors.New("audio backend unavailable")
	}
	a.nameClipMu.Lock()
	defer a.nameClipMu.Unlock()
	held := ttsPlaybackInterruption{api: a}
	if previous := a.nameClipRunning; previous != nil {
		close(previous.stop)
		held = previous.interruption
		a.nameClipRunning = nil
	}
	if !keepMusic {
		// What the earlier name paused is not playing now, so only one of
		// the two sets each flag.
		next := a.interruptPlaybackForTTS()
		if next.resumePlayer {
			held.resumePlayer, held.playerIdentity = true, next.playerIdentity
		}
		if next.resumeSpotify {
			held.resumeSpotify, held.spotifyTrackURI = true, next.spotifyTrackURI
		}
		held.resumePhone = held.resumePhone || next.resumePhone
	}
	backend := a.NewAudioBackend()
	if err := backend.Load(context.Background(), path, a.currentBoxVolume()); err != nil {
		_ = backend.Close()
		go held.resumeAfter(0)
		return err
	}
	clip := &nameClip{stop: make(chan struct{}), interruption: held}
	a.nameClipRunning = clip
	go func() {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		deadline := time.After(30 * time.Second)
	playing:
		for {
			select {
			case <-clip.stop:
				_ = backend.Close()
				return
			case <-deadline:
				break playing
			case <-tick.C:
				s, err := backend.Snapshot()
				if err != nil || s.Ended || (s.Duration > 0 && s.Position >= s.Duration-0.05) {
					break playing
				}
			}
		}
		_ = backend.Close()
		select {
		case <-clip.stop:
			return
		case <-time.After(announcementResumeGap):
		}
		a.nameClipMu.Lock()
		defer a.nameClipMu.Unlock()
		if a.nameClipRunning == clip {
			a.nameClipRunning = nil
			clip.interruption.resumeAfter(0)
		}
	}()
	return nil
}
