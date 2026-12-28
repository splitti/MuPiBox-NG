package server

import (
	"context"
	"errors"
	"strings"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

var errPlayModeUnavailable = errors.New("shuffle and repeat are not available for this content")

// nextRepeat is the order a single button goes through.
func nextRepeat(mode string) string {
	switch mode {
	case core.RepeatAll:
		return core.RepeatOne
	case core.RepeatOne:
		return core.RepeatOff
	}
	return core.RepeatAll
}

// spotifyPlayModes: music only, as for the box's own player. Podcast episodes
// and audiobook chapters are "spotify:episode:…" and "spotify:chapter:…".
func spotifyPlayModes(s spotify.Status) bool {
	return s.Connected && !s.Stopped && s.Track != nil && strings.HasPrefix(s.Track.URI, "spotify:track:")
}

func setSpotifyShuffle(ctx context.Context, client spotify.PlaybackClient, s spotify.Status, on bool) error {
	modes, ok := client.(spotify.PlayModeClient)
	if !ok || !spotifyPlayModes(s) {
		return errPlayModeUnavailable
	}
	return modes.SetShuffle(ctx, on)
}

func setSpotifyRepeat(ctx context.Context, client spotify.PlaybackClient, s spotify.Status, mode string) error {
	modes, ok := client.(spotify.PlayModeClient)
	if !ok || !spotifyPlayModes(s) {
		return errPlayModeUnavailable
	}
	return modes.SetRepeat(ctx, mode)
}

// applyEndAfter tells the player what it may still finish: "power off after
// this album" needs a queue that ends.
func (a *API) applyEndAfter() {
	if a.Player == nil {
		return
	}
	session, _, _, _ := a.Player.QueueEndArmState()
	s := &a.smartAlbumStop
	s.mu.Lock()
	album := s.armed && s.ma == nil && s.session == session
	s.mu.Unlock()
	mode := ""
	for _, finishing := range []string{a.limitEnd.current(), a.tileEnd.current()} {
		if finishing == core.EndAfterTrack {
			mode = finishing
		} else if finishing != "" {
			album = true
		}
	}
	if album && mode == "" {
		mode = core.EndAfterQueue
	}
	_ = a.Player.EndAfter(session, mode)
}
