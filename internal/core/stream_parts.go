package core

import "mupibox/internal/library"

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
