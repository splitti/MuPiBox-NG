package server

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

// budgetDayStart is the hour at which a new day of listening, game, photo and
// tile time begins. There is one box per process; every read of the settings
// refreshes it, so no counter can use another day than the limit it is
// compared with.
var budgetDayStart atomic.Int32

func budgetDay(now time.Time) time.Time {
	if now.Hour() < int(budgetDayStart.Load()) {
		return now.AddDate(0, 0, -1)
	}
	return now
}

const (
	// A limit may let something finish only if it was playing, allowed, right
	// before. Anything started during a lock stops at once.
	limitEndSeen       = 6 * time.Second
	limitEndDefaultMax = 30 * time.Minute
)

// limitEnd lets the running title or album finish after a time limit was
// reached. The box stays locked meanwhile: nothing new can be started.
type limitEnd struct {
	mu     sync.Mutex
	seen   time.Time // last time playback was running and allowed
	seenID nowPlayingIdentity
	heard  time.Time // last time the finishing title or album was running
	active bool
	now    nowPlayingIdentity
	mode   string
	// maximum is the longest time of the rule that until follows.
	maximum time.Duration
	until   time.Time
}

type nowPlayingIdentity struct {
	source  string
	session uint64
	track   string
	album   string
	live    bool
	episode bool // a podcast has no album: it ends with the episode
}

// same reports whether b still belongs to what may finish.
func (a nowPlayingIdentity) same(b nowPlayingIdentity, mode string) bool {
	if a.source != b.source || a.session != b.session {
		return false
	}
	if mode == core.EndAfterTrack || a.episode || b.episode {
		return a.track == b.track
	}
	return a.album == b.album
}

func (a *API) playbackIdentity() (nowPlayingIdentity, bool) {
	now := a.nowPlaying()
	id := nowPlayingIdentity{source: now.Source, live: now.Live}
	switch now.Source {
	case "local":
		if a.Player == nil {
			return id, false
		}
		// The player itself stops at the end of the title or queue.
		id.session, _, _, _ = a.Player.QueueEndArmState()
	case "spotify":
		s := a.Spotify.Status()
		if s.Track == nil {
			return id, false
		}
		id.track, id.album = s.Track.URI, firstText(s.Track.AlbumURI, s.Track.AlbumName)
		id.episode = strings.HasPrefix(id.track, "spotify:episode:")
	default:
		id.track = now.Title + "\x00" + now.Artist + "\x00" + now.Album
		id.album = now.Album
	}
	return id, now.State == "playing" || now.State == "buffering"
}

// limitEndRule returns what may finish for a lock reason. Quiet now, the sleep
// timer and an unknown profile always stop at once.
func limitEndRule(s store.ParentalControlSettings, reason string) (string, time.Duration) {
	mode, minutes := "", 0
	switch reason {
	case "daily_limit":
		mode, minutes = s.LimitEnd, s.LimitEndMaxMinutes
	case "quiet_window", "outside_allowed_hours":
		mode, minutes = s.QuietEnd, s.QuietEndMaxMinutes
	}
	if minutes <= 0 {
		return mode, limitEndDefaultMax
	}
	return mode, time.Duration(minutes) * time.Minute
}

// limitEndNow considers every limit that is reached: a quiet time must not
// hide a daily limit with a stricter end.
func limitEndNow(s store.ParentalControlSettings, r store.ParentalRuntimeState, reason string, now time.Time) (string, time.Duration) {
	if _, ok := r.CurrentProfile(); r.ActiveProfile != "" && !ok {
		return "", 0
	}
	mode, maximum := limitEndRule(s, reason)
	if mode == "" || reason == "daily_limit" || !boxDailyLimitReached(s, r, now) && !profileDailyLimitReached(r, now) {
		return mode, maximum
	}
	daily, dailyMaximum := limitEndRule(s, "daily_limit")
	if daily == "" {
		return "", 0
	}
	if daily == core.EndAfterTrack {
		mode = daily
	}
	return mode, min(maximum, dailyMaximum)
}

func (l *limitEnd) sawPlaying(id nowPlayingIdentity, now time.Time) {
	l.mu.Lock()
	l.seen, l.seenID = now, id
	l.mu.Unlock()
}

func (l *limitEnd) current() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.active {
		return ""
	}
	return l.mode
}

func (l *limitEnd) clear() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	was := l.active
	l.active = false
	return was
}

// hold reports whether playback may go on although its time is over.
// started is true for the call that granted it.
func (l *limitEnd) hold(id nowPlayingIdentity, playing bool, mode string, maximum time.Duration, now time.Time) (held, started bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if mode == "" || id.live {
		l.active = false
		return false, false
	}
	if !playing {
		// Other players are briefly silent between two titles; the box's own
		// player says when it is done.
		gap := now.Sub(l.heard)
		l.active = l.active && now.Before(l.until) && gap >= 0 && gap <= limitEndSeen && l.now.source != "local"
		return l.active, false
	}
	if !l.active {
		if l.seen.IsZero() || now.Sub(l.seen) > limitEndSeen || now.Before(l.seen) || !l.seenID.same(id, mode) {
			return false, false
		}
		// One chance per limit: what follows the title is not "right before".
		l.seen = time.Time{}
		l.active, l.now, l.mode, l.until, l.heard = true, id, mode, now.Add(maximum), now
		l.maximum = maximum
		return true, true
	}
	// Another limit may be reached meanwhile. The stricter end applies.
	same := l.now.same(id, l.mode)
	if l.mode != mode && mode == core.EndAfterTrack {
		l.mode = mode
		l.now.track = id.track
	}
	if maximum < l.maximum {
		l.maximum = maximum
		if until := now.Add(maximum); until.Before(l.until) {
			l.until = until
		}
	}
	l.active = same && now.Before(l.until)
	l.heard = now
	return l.active, false
}

// mayFinish applies hold to what plays right now and tells the player.
func (a *API) mayFinish(ctx context.Context, l *limitEnd, mode string, maximum time.Duration, now time.Time) bool {
	id, playing := a.playbackIdentity()
	held, started := l.hold(id, playing, mode, maximum, now)
	a.applyEndAfter()
	if !started {
		return held
	}
	if id.source == "spotify" {
		if modes, ok := a.Spotify.Client().(spotify.PlayModeClient); ok && a.Spotify.Status().RepeatMode() != core.RepeatOff {
			call, cancel := context.WithTimeout(ctx, 3*time.Second)
			_ = modes.SetRepeat(call, core.RepeatOff)
			cancel()
		}
	}
	german := a.boxLanguage() == "de"
	text := smartLocalized(german, "Time is up. This title may still finish.", "Die Zeit ist um. Dieser Titel darf noch zu Ende spielen.")
	if mode == core.EndAfterQueue {
		text = smartLocalized(german, "Time is up. This album may still finish.", "Die Zeit ist um. Dieses Album darf noch zu Ende spielen.")
	}
	a.setUIMessage("MuPiBox", text, 8000)
	return true
}

func (a *API) stopFinishing(l *limitEnd) {
	if l.clear() {
		a.applyEndAfter()
	}
}
