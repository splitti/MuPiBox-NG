package audio

import "context"

// Backend is serialized by the controller via a dedicated backend mutex
// (HW-001): only one Backend method call may be in flight at a time, but
// unlike before that mutex is no longer the same lock that guards Controller
// state, so Load alone -- the one call slow enough to matter -- accepts a
// context it must honor so a superseding command (Stop/Play/Close) can make
// it return promptly instead of running to its own internal timeout.
// NowPlaying (Phase 11 hardware-acceptance FINAL PLAYER UX POLISH round,
// §2): best-effort ICY "StreamTitle" metadata for a live internet-radio
// stream (e.g. "Artist - Song"), empty for local files or a station that
// doesn't send it -- never fails Snapshot() on its own, see MPV.Snapshot.
type Snapshot struct {
	Position, Duration float64
	Paused, Ended      bool
	NowPlaying         string
	// Buffering: playback waits for the network (mpv paused-for-cache);
	// best-effort like NowPlaying.
	Buffering bool
}
type Backend interface {
	Name() string
	Load(ctx context.Context, path string, volume int) error
	Pause(bool) error
	Volume(int) error
	Seek(float64) error
	Snapshot() (Snapshot, error)
	Stop() error
	Close() error
}
