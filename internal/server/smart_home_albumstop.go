package server

import (
	"context"
	"net/http"
	"sync"
	"time"
)

type smartAlbumStopState struct {
	mu           sync.Mutex
	once         sync.Once
	armed        bool
	firing       bool
	session      uint64
	stopRevision uint64
	revision     uint64
	ma           *maAlbumArm
}

func (a *API) smartHomeFinishAlbum(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !haV1Parse(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		haV1Error(w, 400, "invalid_value", "Expected enabled")
		return
	}
	s := &a.smartAlbumStop
	if !*in.Enabled {
		s.mu.Lock()
		s.revision++
		s.armed = false
		s.ma = nil
		s.mu.Unlock()
		a.applyEndAfter()
		jsonResponse(w, 200, map[string]bool{"active": false})
		return
	}
	if a.Player == nil || a.Connectivity == nil {
		haV1Error(w, 503, "unavailable", "Player or power agent unavailable")
		return
	}
	now := a.nowPlaying()
	if now.Source == "music-assistant" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		arm, e := a.prepareMAAlbumArm(ctx)
		if e != nil {
			haV1Error(w, 409, "unavailable", e.Error())
			return
		}
		s.mu.Lock()
		s.revision++
		s.armed = true
		s.ma = &arm
		s.mu.Unlock()
		jsonResponse(w, 200, map[string]bool{"active": true})
		return
	}
	st := a.Player.Status()
	session, stopRevision, _, _ := a.Player.QueueEndArmState()
	if now.Source != "local" || (st.State != "playing" && st.State != "paused") || st.Index < 0 || st.Index >= len(st.Queue) {
		haV1Error(w, 409, "unavailable", "Requires active local album")
		return
	}
	for _, track := range st.Queue {
		switch track.Provider {
		case "", "local", "nas", "usb", "local-library", "nas-library", "optical", "tidal", "audible", "podcast", "ard-sounds", "jellyfin":
		default:
			haV1Error(w, 409, "unavailable", "Provider does not support natural album completion")
			return
		}
	}
	s.mu.Lock()
	if session != st.PlaybackSession {
		s.mu.Unlock()
		haV1Error(w, 409, "unavailable", "Playback changed; retry")
		return
	}
	s.revision++
	s.armed = true
	s.ma = nil
	s.session = session
	s.stopRevision = stopRevision
	s.mu.Unlock()
	a.applyEndAfter() // repeat would never let the album end
	jsonResponse(w, 200, map[string]bool{"active": true})
}

// Poll only a small local controller snapshot while armed. No persistent power
// action survives restart or a different playback session.
func (a *API) StartSmartAlbumStop() {
	a.smartAlbumStop.once.Do(func() {
		a.runBackground(func(ctx context.Context) {
			tick := time.NewTicker(2 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					a.checkSmartAlbumStop(ctx)
				}
			}
		})
	})
}
func (a *API) smartAlbumStopActive() bool {
	s := &a.smartAlbumStop
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.armed
}
func (a *API) checkSmartAlbumStop(ctx context.Context) {
	s := &a.smartAlbumStop
	s.mu.Lock()
	if !s.armed || s.firing || a.Player == nil {
		s.mu.Unlock()
		return
	}
	if s.ma != nil {
		arm, rev := *s.ma, s.revision
		s.mu.Unlock()
		a.checkMAAlbumStop(ctx, arm, rev)
		return
	}
	session, stopRevision, state, ended := a.Player.QueueEndArmState()
	if session != s.session || stopRevision != s.stopRevision || (state != "stopped" && a.nowPlaying().Source != "local") || state == "error" || (state == "stopped" && !ended) {
		s.armed = false
		s.mu.Unlock()
		return
	}
	if !ended || state != "stopped" {
		s.mu.Unlock()
		return
	}
	revision := s.revision
	s.firing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.firing = false
		if s.revision == revision {
			s.armed = false
		}
		s.mu.Unlock()
	}()
	if a.Connectivity == nil || ctx.Err() != nil || a.parentalPlaybackActive() {
		return
	}
	_ = a.PlayShutdownSoundOnceBlocking(25 * time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	session, stopRevision, state, ended = a.Player.QueueEndArmState()
	if ctx.Err() != nil || !s.armed || s.revision != revision || session != s.session || stopRevision != s.stopRevision || !ended || state != "stopped" || a.parentalPlaybackActive() {
		a.resetShutdownSoundGuard()
		return
	}
	power, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(power, "poweroff", "album"); err != nil {
		a.resetShutdownSoundGuard()
	}
}
