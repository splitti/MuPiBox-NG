package core

import (
	"strconv"

	"mupibox/internal/library"
)

// Long remote streams (Audible books over ~26.5 h) are queued as consecutive
// parts (library.StreamPart). The backend only ever sees positions inside
// the loaded part; Status, seeks and checkpoints use absolute positions in
// the whole media. For every other track these helpers are the identity.

// partOffset is where the track starts within its media, in seconds.
func partOffset(t library.Track) float64 {
	if t.Part == nil {
		return 0
	}
	return t.Part.Offset
}

// partContains reports whether the absolute position (seconds) lies in the
// track's part; the last part also owns the very end of the media.
func partContains(t library.Track, position float64) bool {
	if t.Part == nil {
		return true
	}
	end := t.Part.Offset + t.Part.Duration
	return position >= t.Part.Offset && (position < end || (position <= t.Part.Total && end >= t.Part.Total))
}

// mediaDuration is the duration Status reports: the whole media for parts,
// otherwise what the backend measured.
func mediaDuration(t library.Track, backendDuration float64) float64 {
	if t.Part != nil && t.Part.Total > 0 {
		return t.Part.Total
	}
	if t.Seconds > 0 {
		return t.Seconds
	}
	return backendDuration
}

// partIndex finds the queue item whose part contains the absolute position,
// or -1. Caller must hold mu.
func (c *Controller) partIndex(position float64) int {
	for i, t := range c.st.Queue {
		if t.Part != nil && partContains(t, position) {
			return i
		}
	}
	return -1
}

// startedStream is the part a stream made while it plays (Track.Seconds)
// begins with: at the seek target or the resume position, nil for the
// beginning. Caller must hold mu.
func (c *Controller) startedStream(t library.Track, mode loadMode) *library.StreamPart {
	at := mode.streamAt
	if at == 0 && !mode.restart {
		at = float64(mode.startMS) / 1000
		if at == 0 && (mode.resume || resumesByDefault(t.Provider)) && c.progress != nil && t.ResumePolicy == "position" {
			position, duration, completed, found, err := c.progress.GetProgress(normalizedProvider(t.Provider), t.AccountID, t.ID)
			if err == nil && found && checkpointUsable(position, duration, completed) {
				at = float64(position) / 1000
			}
		}
	}
	if at < 1 || at >= t.Seconds {
		return nil
	}
	return &library.StreamPart{Offset: at, Duration: t.Seconds - at, Total: t.Seconds}
}

// streamPath is the address the backend loads.
func streamPath(t library.Track) string {
	if t.Seconds > 0 && t.Part != nil {
		return t.Path + "?start=" + strconv.FormatInt(int64(t.Part.Offset*1000), 10)
	}
	return t.Path
}
