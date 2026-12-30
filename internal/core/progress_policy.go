package core

// Progress policy shared by every provider the Controller plays (audit
// FINDING-001/-005/-019). The rules in one place:
//
//   - Spoken-word single items (Audible books, podcast and ARD Sounds
//     episodes) resume at their checkpoint on every normal start, like the
//     providers' own apps. Album position restore is explicitly selected by
//     the caller (direct folder UI, "Zuletzt gehört", RFID resume scan).
//     Random playback and other ordinary core album commands start at 0:00.
//   - Command.Restart is the explicit "from the beginning": it overwrites
//     the checkpoint with 0 at once.
//   - Playback the user did not steer there must never move a checkpoint
//     backwards or bury it: see progressGuard.
//   - An explicit seek (any direction), restart, next/previous or a natural
//     track end is a user decision and lifts every guard.

import "strings"

const (
	// minResumePositionMS: shorter checkpoints are never resumed.
	minResumePositionMS = 5000
	// finishedToleranceMS: a checkpoint this close to the end counts as
	// finished and is never resumed into its last seconds.
	finishedToleranceMS = 3000
	// FreshStartHoldMS: a fresh album start that would bury an older
	// unfinished checkpoint of the same album writes its own checkpoint only
	// after this much playback on its first track. The server applies the
	// same value to Spotify albums.
	FreshStartHoldMS = 120_000
)

// resumesByDefault reports whether a normal start of this provider continues
// at the saved position instead of 0:00.
func resumesByDefault(provider string) bool {
	switch provider {
	case "audible", "podcast", "ard-sounds":
		return true
	}
	return false
}

// loadMode tells load() why it runs.
type loadMode struct {
	// restart: explicit "from the beginning"; clears the checkpoint at once.
	restart bool
	// resume: explicit resume ("Zuletzt gehört", RFID resume scan).
	resume bool
	// fresh: first load of a new playback session (category tap, card,
	// remote command) -- not next/previous/auto-advance.
	fresh bool
	// startMS > 0 overrides the stored checkpoint as resume target. Only
	// trusted server code sets it (Audible: local vs. cloud position).
	startMS int64
	// streamAt: where a stream made while it plays (library.Track.Seconds)
	// has to begin, in seconds; only set by an explicit seek.
	streamAt float64
}

// progressKey identifies the checkpoint row a track writes.
func progressKey(provider, accountID, mediaID string) string {
	if provider == "" {
		provider = "local"
	}
	return provider + "\x00" + accountID + "\x00" + mediaID
}

// progressGuard protects an existing checkpoint against playback the user did
// not steer there:
//
//   - floorMS: the track must not be saved below this position (a fresh
//     start at 0:00 over an older checkpoint, or a stream that briefly
//     reports a stale position right after the resume seek).
//   - holdMS: nothing is saved for the session until the first track reached
//     this position (a fresh album start would otherwise bury the older
//     checkpoint of another track of the same album in "Zuletzt gehört").
//
// Both apply only to the track identified by key; loading any other track,
// an explicit seek or a restart lifts the guard.
type progressGuard struct {
	key     string
	floorMS int64
	holdMS  int64
}

// allows reports whether a checkpoint at positionMS may be written for the
// track key, lifting the guard parts that the playback has outgrown.
func (g *progressGuard) allows(key string, positionMS int64, completed bool) bool {
	if g.key == "" || g.key != key {
		return true
	}
	if g.floorMS > 0 {
		if positionMS < g.floorMS && !completed {
			return false
		}
		g.floorMS = 0
	}
	if g.holdMS > 0 {
		if positionMS < g.holdMS && !completed {
			return false
		}
		g.holdMS = 0
	}
	if g.floorMS == 0 && g.holdMS == 0 {
		*g = progressGuard{}
	}
	return true
}

// checkpointUsable reports whether a stored checkpoint is worth resuming.
func checkpointUsable(positionMS, durationMS int64, completed bool) bool {
	if completed || positionMS < minResumePositionMS {
		return false
	}
	return durationMS <= 0 || positionMS < durationMS-finishedToleranceMS
}

func normalizedProvider(provider string) string {
	if strings.TrimSpace(provider) == "" {
		return "local"
	}
	return provider
}
