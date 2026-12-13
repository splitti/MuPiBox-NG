package spotify

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// Own request budget for the Web API.
//
// Spotify's quota (per app, rolling 30 s) is opaque and a 429 can lock the
// app out for a day, so the box counts its own requests and stops sending
// *before* Spotify would push back. The budget is visible and adjustable in
// the admin interface. Hitting it is not an error of the box: requests are
// refused (RateLimitError with Local set) until the oldest counted request
// leaves the window.

// Limits is the adjustable own request budget.
type Limits struct {
	// PerWindow caps requests within any rolling usageWindow (30 s).
	PerWindow int `json:"per_window"`
	// PerHour and PerDay cap the longer windows.
	PerHour int `json:"per_hour"`
	PerDay  int `json:"per_day"`
	// BackgroundGapMS is the minimum spacing between background (slow
	// warm-up) requests. Requests caused by a tap are not spaced this way.
	BackgroundGapMS int `json:"background_gap_ms"`
	// PreloadGapMS is the spacing of a manually started preload ("Vorladen").
	// 0 in stored data from before this field existed means the default.
	PreloadGapMS int `json:"preload_gap_ms"`
}

const (
	usageWindow = 30 * time.Second
	usageHour   = time.Hour
	usageDay    = 24 * time.Hour
	// maxLocalWait: a tap whose request would only have to wait this long
	// for the 30 s window to free a slot simply waits instead of failing.
	maxLocalWait = 3 * time.Second
	// persistEvery bounds how often the usage snapshot is handed to the
	// persistence hook.
	persistEvery = 5 * time.Second
)

// DefaultLimits are deliberately conservative: an artist open costs about 5
// requests, a full 22-page series crawl about 22 -- spread over minutes.
//
// The numbers come from experience, not from Spotify's docs (which state no
// figures for development-mode apps): a preload at about 18 requests per 30 s
// (88 in 2.5 min, 101 within the hour) was answered with a 24 h lockout, while
// 12 requests in 40 s were fine. Both lockouts came with Retry-After 86400, far
// below any 30 s rate-limit estimate, which points at the per developer account
// quota introduced in July 2026. Hence 10 per 30 s (a preload uses at most 70 %
// of that) and 60 per hour. The day budget was 80 until 2026-10-21: boxes
// stopped at it while Spotify had not locked them, and MuPiBox Classic runs
// without any day budget, so it is 300 now (the lockouts seen were bursts).
// Every lockout the box experiences lowers its own limits (see LimitEvent).
func DefaultLimits() Limits {
	return Limits{PerWindow: 10, PerHour: 60, PerDay: 300, BackgroundGapMS: 6000, PreloadGapMS: 3000}
}

// IsOldDefault reports the stored limits that were the default before the day
// budget was raised (10 / 60 / 80): they are no lesson of a lockout, so the
// current default replaces them.
func (l Limits) IsOldDefault() bool {
	return l.PerWindow == 10 && l.PerHour == 60 && l.PerDay == 80
}

// LimitEvent describes the box's own request counts at the moment Spotify
// answered 429 -- what the real limit turned out to be. The server uses it to
// lower its own limits below that point.
type LimitEvent struct {
	At         time.Time `json:"at"`
	Window     int       `json:"window"` // requests in the 30 s before the 429
	Hour       int       `json:"hour"`
	Day        int       `json:"day"`
	RetryAfter int       `json:"retry_after_seconds"`
	// Reason is Spotify's "reason" of the 429 ("QUOTA_EXCEEDED" = the per
	// developer account quota, anything else/empty = ordinary rate limit).
	Reason string `json:"reason,omitempty"`
}

// Validate rejects values that would either disable the protection or make
// the Web API unusable.
func (l Limits) Validate() error {
	l = l.normalized()
	switch {
	case l.PerWindow < 1 || l.PerWindow > 120:
		return errors.New("per_window must be between 1 and 120")
	case l.PerHour < l.PerWindow || l.PerHour > 5000:
		return errors.New("per_hour must be between per_window and 5000")
	case l.PerDay < l.PerHour || l.PerDay > 50000:
		return errors.New("per_day must be between per_hour and 50000")
	case l.BackgroundGapMS < 500 || l.BackgroundGapMS > 60000:
		return errors.New("background_gap_ms must be between 500 and 60000")
	case l.PreloadGapMS < 300 || l.PreloadGapMS > 60000:
		return errors.New("preload_gap_ms must be between 300 and 60000")
	}
	return nil
}

// normalized fills fields that older stored settings do not have.
func (l Limits) normalized() Limits {
	if l.PreloadGapMS == 0 {
		l.PreloadGapMS = DefaultLimits().PreloadGapMS
	}
	return l
}

// UsageState is the persisted request history: exact timestamps for the last
// hour and per-hour buckets for the last day.
type UsageState struct {
	RecentMS []int64       `json:"recent_ms"`
	Hours    map[int64]int `json:"hours"` // hour start (unix seconds) -> requests
	// CauseHours splits Hours by cause (tap, background, preload).
	CauseHours map[string]map[int64]int `json:"cause_hours,omitempty"`
}

// Usage is a snapshot of the counters for display.
type Usage struct {
	Window        int    `json:"window"`
	Hour          int    `json:"hour"`
	Day           int    `json:"day"`
	WindowSeconds int    `json:"window_seconds"`
	Limits        Limits `json:"limits"`
	// DayByCause: the last 24 h by cause (tap, background, preload), so the
	// admin shows what spent the budget.
	DayByCause map[string]int `json:"day_by_cause"`
}

// usageTracker keeps the request history; all methods need the client lock.
type usageTracker struct {
	recent      []time.Time // sorted, last hour (may hold future reserved slots)
	hours       map[int64]int
	causeHours  map[string]map[int64]int
	lastPersist time.Time
	dirty       bool
}

func (u *usageTracker) prune(now time.Time) {
	cutoff := now.Add(-usageHour)
	i := sort.Search(len(u.recent), func(i int) bool { return u.recent[i].After(cutoff) })
	u.recent = u.recent[i:]
	dayCutoff := now.Add(-usageDay).Unix()
	for h := range u.hours {
		if h+3600 <= dayCutoff {
			delete(u.hours, h)
		}
	}
	for _, hours := range u.causeHours {
		for h := range hours {
			if h+3600 <= dayCutoff {
				delete(hours, h)
			}
		}
	}
}

// dayByCause sums the cause buckets of the last 24 h.
func (u *usageTracker) dayByCause(now time.Time) map[string]int {
	out := map[string]int{}
	cutoff := now.Add(-usageDay).Unix()
	for cause, hours := range u.causeHours {
		for h, n := range hours {
			if h+3600 > cutoff {
				out[cause] += n
			}
		}
	}
	return out
}

func (u *usageTracker) count(now time.Time, span time.Duration) int {
	cutoff := now.Add(-span)
	i := sort.Search(len(u.recent), func(i int) bool { return u.recent[i].After(cutoff) })
	return len(u.recent) - i
}

// dayCount sums the hour buckets of the last 24 h.
func (u *usageTracker) dayCount(now time.Time) int {
	total := 0
	cutoff := now.Add(-usageDay).Unix()
	for h, n := range u.hours {
		if h+3600 > cutoff {
			total += n
		}
	}
	return total
}

func (u *usageTracker) record(at time.Time, cause string) {
	u.recent = append(u.recent, at)
	sort.Slice(u.recent, func(i, j int) bool { return u.recent[i].Before(u.recent[j]) })
	if u.hours == nil {
		u.hours = map[int64]int{}
	}
	u.hours[at.Truncate(time.Hour).Unix()]++
	if u.causeHours == nil {
		u.causeHours = map[string]map[int64]int{}
	}
	if u.causeHours[cause] == nil {
		u.causeHours[cause] = map[int64]int{}
	}
	u.causeHours[cause][at.Truncate(time.Hour).Unix()]++
	u.dirty = true
}

// unrecord removes one request recorded at exactly at (a reservation that
// was never sent). Unknown entries are ignored.
func (u *usageTracker) unrecord(at time.Time, cause string) {
	i := sort.Search(len(u.recent), func(i int) bool { return !u.recent[i].Before(at) })
	if i >= len(u.recent) || !u.recent[i].Equal(at) {
		return
	}
	u.recent = append(u.recent[:i], u.recent[i+1:]...)
	hour := at.Truncate(time.Hour).Unix()
	if u.hours[hour] > 1 {
		u.hours[hour]--
	} else {
		delete(u.hours, hour)
	}
	if hours := u.causeHours[cause]; hours != nil {
		if hours[hour] > 1 {
			hours[hour]--
		} else {
			delete(hours, hour)
		}
	}
	u.dirty = true
}

// freeAt returns when one more request fits into the span's limit (zero if
// it fits now).
func (u *usageTracker) freeAt(now time.Time, span time.Duration, limit int) time.Time {
	cutoff := now.Add(-span)
	i := sort.Search(len(u.recent), func(i int) bool { return u.recent[i].After(cutoff) })
	inWindow := u.recent[i:]
	if len(inWindow) < limit {
		return time.Time{}
	}
	// the (len-limit+1)-th oldest must expire
	return inWindow[len(inWindow)-limit].Add(span)
}

// dayFreeAt: the day budget frees when enough hour buckets roll off; the
// earliest guaranteed point is the end of the oldest non-empty bucket.
func (u *usageTracker) dayFreeAt(now time.Time, limit int) time.Time {
	if u.dayCount(now) < limit {
		return time.Time{}
	}
	var oldest int64 = -1
	cutoff := now.Add(-usageDay).Unix()
	for h, n := range u.hours {
		if n > 0 && h+3600 > cutoff && (oldest < 0 || h < oldest) {
			oldest = h
		}
	}
	if oldest < 0 {
		return time.Time{}
	}
	return time.Unix(oldest, 0).Add(usageDay + time.Hour)
}

func (u *usageTracker) state() UsageState {
	st := UsageState{Hours: map[int64]int{}}
	for _, at := range u.recent {
		st.RecentMS = append(st.RecentMS, at.UnixMilli())
	}
	for h, n := range u.hours {
		st.Hours[h] = n
	}
	for cause, hours := range u.causeHours {
		if st.CauseHours == nil {
			st.CauseHours = map[string]map[int64]int{}
		}
		st.CauseHours[cause] = map[int64]int{}
		for h, n := range hours {
			st.CauseHours[cause][h] = n
		}
	}
	return st
}

func (u *usageTracker) restore(st UsageState, now time.Time) {
	u.recent = u.recent[:0]
	for _, ms := range st.RecentMS {
		u.recent = append(u.recent, time.UnixMilli(ms))
	}
	sort.Slice(u.recent, func(i, j int) bool { return u.recent[i].Before(u.recent[j]) })
	u.hours = map[int64]int{}
	for h, n := range st.Hours {
		u.hours[h] = n
	}
	u.causeHours = map[string]map[int64]int{}
	for cause, hours := range st.CauseHours {
		u.causeHours[cause] = map[int64]int{}
		for h, n := range hours {
			u.causeHours[cause][h] = n
		}
	}
	u.prune(now)
}

// LimitError is what a locally enforced limit looks like to callers; it is a
// RateLimitError so every existing 429 handling (HTTP 429 + Retry-After,
// worker pause, UI message) applies unchanged.
func localLimit(until time.Time, reason string) *RateLimitError {
	return &RateLimitError{Until: until, Local: true, Reason: reason}
}

func (e *RateLimitError) describe() string {
	if e.Local {
		return fmt.Sprintf("own spotify request limit reached (%s)", e.Reason)
	}
	return "spotify Web API rate limit hit"
}
