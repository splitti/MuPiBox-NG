package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var webAPIBase = "https://api.spotify.com/v1"

// maxPaginatedItems caps how many items a single artist/album/playlist
// fetch follows across "next" pages -- generous for a family's own
// listening (even a 500-track playlist fits), but bounded so a pathological
// input can never make the box fetch/cache an unbounded amount of data.
const maxPaginatedItems = 500

// CatalogImage mirrors Spotify's image object (artist/album covers).
type CatalogImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// CatalogArtist, CatalogAlbum, CatalogShow, CatalogEpisode and CatalogTrack mirror the subset of Spotify's Web API objects
// MuPiBox-NG actually displays -- see docs/spotify.md's Phase 3B section.
type CatalogArtist struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	URI    string         `json:"uri"`
	Images []CatalogImage `json:"images"`
}
type CatalogAlbum struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	URI         string          `json:"uri"`
	Images      []CatalogImage  `json:"images"`
	AlbumType   string          `json:"album_type"`
	ReleaseDate string          `json:"release_date"`
	TotalTracks int             `json:"total_tracks"`
	Artists     []CatalogArtist `json:"artists"`
}
type CatalogPlaylist struct {
	Description string         `json:"description,omitempty"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	URI         string         `json:"uri"`
	Images      []CatalogImage `json:"images"`
}

type CatalogShow struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	URI           string         `json:"uri"`
	Images        []CatalogImage `json:"images"`
	Publisher     string         `json:"publisher,omitempty"`
	Description   string         `json:"description,omitempty"`
	TotalEpisodes int            `json:"total_episodes,omitempty"`
}

type CatalogEpisode struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	URI         string         `json:"uri"`
	Images      []CatalogImage `json:"images"`
	DurationMS  int64          `json:"duration_ms"`
	ReleaseDate string         `json:"release_date,omitempty"`
	Description string         `json:"description,omitempty"`
	IsPlayable  *bool          `json:"is_playable,omitempty"`
}

type CatalogSearchResult struct {
	Artists   []CatalogArtist   `json:"artists"`
	Albums    []CatalogAlbum    `json:"albums"`
	Playlists []CatalogPlaylist `json:"playlists"`
	Shows     []CatalogShow     `json:"shows"`
}

type CatalogTrack struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	URI         string          `json:"uri"`
	IsPlayable  *bool           `json:"is_playable,omitempty"`
	DurationMS  int64           `json:"duration_ms"`
	TrackNumber int             `json:"track_number"`
	DiscNumber  int             `json:"disc_number"`
	Artists     []CatalogArtist `json:"artists"`
}

func (i CatalogImage) small() string {
	return i.URL
}

// PreferredImage returns the smallest available image at least
// minSize pixels wide (falls back to the largest available if none meet
// that bound), since Spotify orders images widest-first and the touch UI
// never needs a full-resolution artist photo for a grid thumbnail.
func PreferredImage(images []CatalogImage, minSize int) string {
	if len(images) == 0 {
		return ""
	}
	for i := len(images) - 1; i >= 0; i-- {
		if images[i].Width >= minSize || images[i].Height >= minSize {
			return images[i].small()
		}
	}
	// Nothing met the bound: images[0] is the largest available (Spotify
	// orders widest-first), the closest we can get.
	return images[0].small()
}

// ResourceType is a Spotify content type MuPiBox-NG understands.
type ResourceType string

const (
	ResourceArtist   ResourceType = "artist"
	ResourceAlbum    ResourceType = "album"
	ResourcePlaylist ResourceType = "playlist"
	ResourceShow     ResourceType = "show"
	ResourceTrack    ResourceType = "track"
)

func validResourceType(t ResourceType) bool {
	switch t {
	case ResourceArtist, ResourceAlbum, ResourcePlaylist, ResourceShow, ResourceTrack:
		return true
	default:
		return false
	}
}

// ParseURL extracts a resource type and ID from a Spotify URL or URI.
// Handles both "spotify:artist:ID" URIs and "https://open.spotify.com/..."
// links, including locale path segments Spotify inserts (e.g.
// "/intl-de/artist/ID"): rather than special-casing every locale, this
// scans path segments for the first one that names a known resource type
// and takes the next segment as the ID, so any unrecognized segment
// (locale or otherwise) in between is simply skipped.
func ParseURL(raw string) (ResourceType, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", fmt.Errorf("empty input")
	}
	if strings.HasPrefix(raw, "spotify:") {
		parts := strings.Split(raw, ":")
		if len(parts) >= 3 {
			t := ResourceType(parts[1])
			id := strings.TrimSpace(parts[2])
			if validResourceType(t) && id != "" {
				return t, id, nil
			}
		}
		return "", "", fmt.Errorf("could not parse spotify URI %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("invalid URL: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	if host != "open.spotify.com" && !strings.HasSuffix(host, ".spotify.com") {
		return "", "", fmt.Errorf("not a spotify.com URL: %q", raw)
	}
	segments := []string{}
	for _, s := range strings.Split(u.Path, "/") {
		if s != "" {
			segments = append(segments, s)
		}
	}
	for i := 0; i+1 < len(segments); i++ {
		t := ResourceType(segments[i])
		if validResourceType(t) {
			id := segments[i+1]
			if id == "" {
				continue
			}
			return t, id, nil
		}
	}
	return "", "", fmt.Errorf("no recognizable Spotify resource type/id in %q", raw)
}

// WebAPIClient calls the Spotify Web API's public catalog endpoints
// (artist/album/playlist/show/track/episode lookup) using a token from tokenSource,
// which is expected to already handle refreshing (see AuthManager.AccessToken).
//
// Every request passes one gate (see reserveSlot) that (1) refuses to touch
// the network while a Retry-After window from an earlier 429 is still open
// -- hammering a limited API only prolongs the block -- (2) spaces requests
// out so a burst (e.g. many artists added at once) can never exceed the
// per-window quota, and (3) keeps background work (cache warm-up) at a much
// lower rate than interactive taps so it can neither trigger a limit nor
// delay the touch UI.
type WebAPIClient struct {
	http        *http.Client
	base        string
	tokenSource func(ctx context.Context) (string, error)
	// userTokenSource (optional) is the account's token for account-bound
	// requests when tokenSource gives app tokens, see tokenFor.
	userTokenSource func(ctx context.Context) (string, error)
	// market is the country for catalog requests; app tokens have no
	// account country, and Spotify then treats shows as unavailable.
	market string

	mu             sync.Mutex
	blockedUntil   time.Time
	lastRequest    time.Time
	lastBackground time.Time
	lastPreload    time.Time
	minInterval    time.Duration
	backgroundGap  time.Duration
	onRateLimit    func(until time.Time)
	now            func() time.Time
	slow           float64   // >1 after a 429: request spacing is multiplied by it
	slowAt         time.Time // when slow was last raised
	limits         Limits
	lastLimit      *LimitEvent
	blockReason    string
	usage          usageTracker
	usageHook      func(UsageState)
	// usageSeq numbers usage snapshots; persistMu/persistedSeq make sure the
	// hook (a database write, run outside mu) never stores an older
	// snapshot over a newer one.
	usageSeq     uint64
	persistMu    sync.Mutex
	persistedSeq uint64
	// invalidateToken (optional) drops a token Spotify rejected with 401.
	invalidateToken func(token string)

	flightMu sync.Mutex
	flights  map[string]*flight
}

// flight is one in-progress GET that identical concurrent requests share.
type flight struct {
	done chan struct{}
	data []byte
	err  error
}

const (
	// defaultMinInterval spaces all requests (~3 per second sustained).
	defaultMinInterval = 350 * time.Millisecond
	// defaultRateLimitBlock applies when a 429 carries no Retry-After.
	defaultRateLimitBlock = 60 * time.Second
	// A 429 doubles the request spacing (up to maxSlowdown times); the factor
	// halves for every slowdownHalfLife without another 429, so the box
	// approaches its normal pace again only slowly.
	maxSlowdown      = 8.0
	slowdownHalfLife = 30 * time.Minute
)

// RateLimitError reports that the Web API is (or was just found to be)
// rate limited. No request is sent while Until lies in the future.
type RateLimitError struct {
	Until time.Time
	// SpotifyReason is the "reason" field of Spotify's 429 body: since July
	// 2026 "QUOTA_EXCEEDED" tells the (per developer account) quota apart from
	// the ordinary 30 s rate limit. Empty for own-limit errors and when the
	// body carries none.
	SpotifyReason string
	// Local is true when the box's own request budget (see Limits) refused
	// the request; false when Spotify answered 429.
	Local  bool
	Reason string // "window", "hour" or "day" for Local errors
}

func (e *RateLimitError) Error() string {
	wait := time.Until(e.Until).Round(time.Second)
	if wait < 0 {
		wait = 0
	}
	if e.SpotifyReason != "" {
		return fmt.Sprintf("%s (%s), retry after %s", e.describe(), e.SpotifyReason, wait)
	}
	return fmt.Sprintf("%s, retry after %s", e.describe(), wait)
}

// RetryAfter is the remaining time until requests are allowed again.
func (e *RateLimitError) RetryAfter() time.Duration {
	if wait := time.Until(e.Until); wait > 0 {
		return wait
	}
	return 0
}

// IsRateLimited reports whether err is (or wraps) a *RateLimitError.
func IsRateLimited(err error) (*RateLimitError, bool) {
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return rl, true
	}
	return nil, false
}

type backgroundKey struct{}

// WithBackground marks ctx as background work (cache warm-up, prefetch):
// such requests run at defaultBackgroundGap instead of defaultMinInterval.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

type preloadKey struct{}

// WithPreload marks ctx as a manually started preload (admin "Vorladen"): it
// runs faster than background warm-up (Limits.PreloadGapMS) but always leaves
// headroom in the 30 s window for taps, and it stops at the hour/day limits.
func WithPreload(ctx context.Context) context.Context {
	return context.WithValue(ctx, preloadKey{}, true)
}

func isPreload(ctx context.Context) bool {
	v, _ := ctx.Value(preloadKey{}).(bool)
	return v
}

// IsBackgroundContext reports whether ctx is marked as background or preload
// work (not caused by a tap).
func IsBackgroundContext(ctx context.Context) bool { return isBackground(ctx) }

// isBackground is true for background warm-up and for preloads (both are
// "not caused by a tap").
func isBackground(ctx context.Context) bool {
	v, _ := ctx.Value(backgroundKey{}).(bool)
	return v || isPreload(ctx)
}

// requestMode is how urgent a request is.
type requestMode int

const (
	modeTap requestMode = iota
	modeBackground
	modePreload
)

func modeOf(ctx context.Context) requestMode {
	switch {
	case isPreload(ctx):
		return modePreload
	case isBackground(ctx):
		return modeBackground
	}
	return modeTap
}

// preloadHeadroom is the share of the 30 s window a preload may use; the rest
// stays free so taps are never refused because a preload ran at full speed.
const preloadHeadroom = 0.7

// backgroundBudgetShare is the share of the hour and day budget background
// warm-up and preloads may use. The rest is kept for taps: a preload that
// falls back to the Web API must not leave a child's tap on new content
// refused until the next day.
const backgroundBudgetShare = 0.25

func budgetShare(limit int) int {
	if n := int(float64(limit) * backgroundBudgetShare); n >= 1 {
		return n
	}
	return 1
}

func (m requestMode) String() string {
	switch m {
	case modeBackground:
		return "background"
	case modePreload:
		return "preload"
	}
	return "tap"
}

func NewWebAPIClient(tokenSource func(ctx context.Context) (string, error)) *WebAPIClient {
	c := &WebAPIClient{
		http: &http.Client{Timeout: 10 * time.Second}, base: webAPIBase, tokenSource: tokenSource,
		minInterval: defaultMinInterval, now: time.Now, limits: DefaultLimits(),
	}
	c.backgroundGap = time.Duration(c.limits.BackgroundGapMS) * time.Millisecond
	return c
}

// NewWebAPIClientWithBaseURL is NewWebAPIClient with a caller-chosen API
// base URL instead of the real api.spotify.com -- used by internal/server's
// tests to point a client at a local httptest server without any exported
// package-level mutable state.
func NewWebAPIClientWithBaseURL(tokenSource func(ctx context.Context) (string, error), base string) *WebAPIClient {
	c := NewWebAPIClient(tokenSource)
	c.base = base
	return c
}

// SetSpacing overrides the request spacing (tests, tuning).
func (c *WebAPIClient) SetSpacing(minInterval, backgroundGap time.Duration) {
	c.mu.Lock()
	c.minInterval, c.backgroundGap = minInterval, backgroundGap
	c.mu.Unlock()
}

// SetRateLimitHook registers a callback invoked (outside any lock) whenever
// a 429 opens a new block window, so the caller can persist it across
// restarts.
func (c *WebAPIClient) SetRateLimitHook(fn func(until time.Time)) {
	c.mu.Lock()
	c.onRateLimit = fn
	c.mu.Unlock()
}

// BlockedUntil returns the end of the current rate-limit block, or the zero
// time when requests are allowed.
func (c *WebAPIClient) BlockedUntil() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blockedUntil.After(c.now()) {
		return c.blockedUntil
	}
	return time.Time{}
}

// ClearBlock forgets a 429 window, the slowdown and the own request counters.
// Used when the app (client id) changes: those limits belonged to the old app.
func (c *WebAPIClient) ClearBlock() {
	c.mu.Lock()
	c.blockedUntil = time.Time{}
	c.blockReason = ""
	c.slow, c.slowAt = 0, time.Time{}
	c.usage = usageTracker{}
	c.mu.Unlock()
}

// RestoreBlock re-applies a persisted block window after a restart.
func (c *WebAPIClient) RestoreBlock(until time.Time) {
	c.mu.Lock()
	if until.After(c.blockedUntil) {
		c.blockedUntil = until
	}
	c.mu.Unlock()
}

// slowdownFactor is the current spacing multiplier (1 = normal pace). The
// caller must hold c.mu.
func (c *WebAPIClient) slowdownFactor(now time.Time) float64 {
	if c.slow <= 1 {
		return 1
	}
	f := c.slow
	for elapsed := now.Sub(c.slowAt); elapsed >= slowdownHalfLife && f > 1; elapsed -= slowdownHalfLife {
		f /= 2
	}
	if f < 1 {
		f = 1
	}
	return f
}

// SlowdownFactor exposes the current spacing multiplier (status/tests).
func (c *WebAPIClient) SlowdownFactor() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.slowdownFactor(c.now())
}

// slotReservation identifies one counted request so it can be handed back
// when the request provably never reached Spotify (see releaseSlot).
type slotReservation struct {
	at    time.Time
	cause string
}

// reserveSlot returns how long the caller must wait before sending, or a
// *RateLimitError if the API is currently blocked. Slots are handed out
// under the lock (FIFO), the wait itself happens outside it.
func (c *WebAPIClient) reserveSlot(mode requestMode) (time.Duration, error) {
	delay, _, err := c.reserve(mode)
	return delay, err
}

func (c *WebAPIClient) reserve(mode requestMode) (time.Duration, slotReservation, error) {
	c.mu.Lock()
	delay, slot, err := c.reserveLocked(mode)
	persist := c.usageSnapshotLocked(c.now())
	c.mu.Unlock()
	// The hook writes to the database: never while other requests (taps
	// included) wait for mu (audit FINDING-018).
	persist()
	return delay, slot, err
}

// releaseSlot hands back a reservation whose request never left the box
// (DNS or connect failure, no token, cancelled before sending), so a flaky
// Wi-Fi cannot use up the budget without Spotify ever seeing a request
// (audit FINDING-008). The request spacing stays as reserved.
func (c *WebAPIClient) releaseSlot(slot slotReservation) {
	if slot.at.IsZero() {
		return
	}
	c.mu.Lock()
	c.usage.unrecord(slot.at, slot.cause)
	persist := c.usageSnapshotLocked(c.now())
	c.mu.Unlock()
	persist()
}

func (c *WebAPIClient) reserveLocked(mode requestMode) (time.Duration, slotReservation, error) {
	background := mode != modeTap
	now := c.now()
	if c.blockedUntil.After(now) {
		return 0, slotReservation{}, &RateLimitError{Until: c.blockedUntil}
	}
	c.usage.prune(now)
	// The longer budgets first: if several are used up, the one that lasts
	// longest is the one to report.
	if t := c.usage.dayFreeAt(now, c.limits.PerDay); !t.IsZero() {
		return 0, slotReservation{}, localLimit(t, "day")
	}
	if t := c.usage.freeAt(now, usageHour, c.limits.PerHour); !t.IsZero() {
		return 0, slotReservation{}, localLimit(t, "hour")
	}
	if background {
		if t := c.usage.dayFreeAt(now, budgetShare(c.limits.PerDay)); !t.IsZero() {
			return 0, slotReservation{}, localLimit(t, "day-share")
		}
		if t := c.usage.freeAt(now, usageHour, budgetShare(c.limits.PerHour)); !t.IsZero() {
			return 0, slotReservation{}, localLimit(t, "hour-share")
		}
	}
	var localWait time.Time
	if t := c.usage.freeAt(now, usageWindow, c.limits.PerWindow); !t.IsZero() {
		if background || t.Sub(now) > maxLocalWait {
			return 0, slotReservation{}, localLimit(t, "window")
		}
		localWait = t // a tap only waits for the short window to free up
	}
	factor := c.slowdownFactor(now)
	at := c.lastRequest.Add(time.Duration(float64(c.minInterval) * factor))
	if localWait.After(at) {
		at = localWait
	}
	switch mode {
	case modeBackground:
		if bg := c.lastBackground.Add(time.Duration(float64(c.backgroundGap) * factor)); bg.After(at) {
			at = bg
		}
	case modePreload:
		gap := time.Duration(c.limits.PreloadGapMS) * time.Millisecond
		if pl := c.lastPreload.Add(time.Duration(float64(gap) * factor)); pl.After(at) {
			at = pl
		}
		// keep (1-headroom) of the window for taps
		keep := int(float64(c.limits.PerWindow) * preloadHeadroom)
		if keep < 1 {
			keep = 1
		}
		if t := c.usage.freeAt(now, usageWindow, keep); t.After(at) {
			at = t
		}
	}
	if at.Before(now) {
		at = now
	}
	c.lastRequest = at
	switch mode {
	case modeBackground:
		c.lastBackground = at
	case modePreload:
		c.lastPreload = at
	}
	c.usage.record(at, mode.String())
	return at.Sub(now), slotReservation{at: at, cause: mode.String()}, nil
}

// usageSnapshotLocked takes a snapshot for the persistence hook at most
// every persistEvery and returns the call that stores it; the caller runs it
// after releasing mu.
func (c *WebAPIClient) usageSnapshotLocked(now time.Time) func() {
	if c.usageHook == nil || !c.usage.dirty || now.Sub(c.usage.lastPersist) < persistEvery {
		return func() {}
	}
	c.usage.lastPersist, c.usage.dirty = now, false
	c.usageSeq++
	hook, state, seq := c.usageHook, c.usage.state(), c.usageSeq
	return func() {
		c.persistMu.Lock()
		defer c.persistMu.Unlock()
		if seq <= c.persistedSeq {
			return
		}
		c.persistedSeq = seq
		hook(state)
	}
}

// SetLimitsUnchecked applies limits without validation. Tests only: it lets
// them use budgets (hour below the window, ...) the admin API would refuse.
func (c *WebAPIClient) SetLimitsUnchecked(l Limits) {
	c.mu.Lock()
	c.limits = l.normalized()
	c.backgroundGap = time.Duration(c.limits.BackgroundGapMS) * time.Millisecond
	c.mu.Unlock()
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// LastLimitEvent returns what the box had sent when Spotify last answered 429
// (nil if that never happened in this run).
func (c *WebAPIClient) LastLimitEvent() *LimitEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastLimit == nil {
		return nil
	}
	e := *c.lastLimit
	return &e
}

// SetPreloadGap overrides the preload spacing without the validation range
// (tests).
func (c *WebAPIClient) SetPreloadGap(d time.Duration) {
	c.mu.Lock()
	c.limits.PreloadGapMS = int(d / time.Millisecond)
	c.mu.Unlock()
}

// SetLimits applies a validated own request budget.
func (c *WebAPIClient) SetLimits(l Limits) error {
	l = l.normalized()
	if err := l.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	c.limits = l
	c.backgroundGap = time.Duration(l.BackgroundGapMS) * time.Millisecond
	c.mu.Unlock()
	return nil
}

// Limits returns the active own request budget.
func (c *WebAPIClient) Limits() Limits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits
}

// Usage returns the request counters of the rolling windows.
func (c *WebAPIClient) Usage() Usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.usage.prune(now)
	return Usage{Window: c.usage.count(now, usageWindow), Hour: c.usage.count(now, usageHour), Day: c.usage.dayCount(now),
		WindowSeconds: int(usageWindow / time.Second), Limits: c.limits, DayByCause: c.usage.dayByCause(now)}
}

// LocalBlockedUntil reports when the own budget lets the next request pass
// again; zero when it currently does.
func (c *WebAPIClient) LocalBlockedUntil() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.usage.prune(now)
	var until time.Time
	for _, t := range []time.Time{
		c.usage.freeAt(now, usageWindow, c.limits.PerWindow),
		c.usage.freeAt(now, usageHour, c.limits.PerHour),
		c.usage.dayFreeAt(now, c.limits.PerDay),
	} {
		if t.After(until) {
			until = t
		}
	}
	return until
}

// UsageState returns the persistable request history (used for a final flush
// at shutdown).
func (c *WebAPIClient) UsageState() UsageState {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.usage.prune(c.now())
	return c.usage.state()
}

// SetUsageHook registers the persistence callback for the request history;
// RestoreUsage loads a previously persisted one (at start).
func (c *WebAPIClient) SetUsageHook(fn func(UsageState)) {
	c.mu.Lock()
	c.usageHook = fn
	c.mu.Unlock()
}

func (c *WebAPIClient) RestoreUsage(st UsageState) {
	c.mu.Lock()
	c.usage.restore(st, c.now())
	c.mu.Unlock()
}

// block opens (or extends) a rate-limit window and notifies the hook.
func (c *WebAPIClient) block(wait time.Duration, reason string) *RateLimitError {
	c.mu.Lock()
	now := c.now()
	// Every fresh 429 slows the box down for good (halving every 30 min).
	next := c.slowdownFactor(now) * 2
	if next > maxSlowdown {
		next = maxSlowdown
	}
	c.slow, c.slowAt = next, now
	// what the real limit was: our own counts, without the request that just
	// got refused
	c.usage.prune(now)
	c.lastLimit = &LimitEvent{At: now, Window: max0(c.usage.count(now, usageWindow) - 1), Hour: max0(c.usage.count(now, usageHour) - 1),
		Day: max0(c.usage.dayCount(now) - 1), RetryAfter: int(wait / time.Second), Reason: reason}
	until := now.Add(wait)
	extended := until.After(c.blockedUntil)
	if extended {
		c.blockedUntil = until
		c.blockReason = reason
	}
	until = c.blockedUntil
	blockReason := c.blockReason
	hook := c.onRateLimit
	c.mu.Unlock()
	if extended && hook != nil {
		hook(until)
	}
	return &RateLimitError{Until: until, SpotifyReason: blockReason}
}

// maxRetryAfter bounds how long get() will actually wait out a 429 before
// giving up -- docs/spotify.md promises Retry-After is honored with
// backoff, but an admin request (or a background cache refresh) must not
// hang indefinitely on a large server-supplied value.
const maxRetryAfter = 10 * time.Second

func (c *WebAPIClient) get(ctx context.Context, path string, out any) error {
	data, err := c.getShared(ctx, path)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode spotify response for %s: %w", path, err)
	}
	return nil
}

// getShared merges identical concurrent GETs into one request (two clients
// opening the same artist, a tap arriving while the same page is already on
// its way): the followers wait for the leader's answer instead of sending
// their own. Background and interactive requests are kept apart because
// they run at different speeds.
func (c *WebAPIClient) getShared(ctx context.Context, path string) ([]byte, error) {
	key := path
	switch modeOf(ctx) {
	case modeBackground:
		key += "|background"
	case modePreload:
		key += "|preload"
	}
	c.flightMu.Lock()
	if c.flights == nil {
		c.flights = map[string]*flight{}
	}
	if f, ok := c.flights[key]; ok {
		c.flightMu.Unlock()
		select {
		case <-f.done:
			if f.err != nil && ctx.Err() == nil && errors.Is(f.err, context.Canceled) {
				return c.getShared(ctx, path) // the leader was cancelled, not us
			}
			return f.data, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f := &flight{done: make(chan struct{})}
	c.flights[key] = f
	c.flightMu.Unlock()
	f.data, f.err = c.getWithRetry(ctx, path, true)
	c.flightMu.Lock()
	delete(c.flights, key)
	c.flightMu.Unlock()
	close(f.done)
	return f.data, f.err
}

func (c *WebAPIClient) getWithRetry(ctx context.Context, path string, allowRetry bool) ([]byte, error) {
	return c.getAttempt(ctx, path, allowRetry, true)
}

// getAttempt sends one counted GET. allowRetry permits one wait for a short
// Retry-After (429); authRetry permits one retry with a fresh token after a
// 401. Neither ever loops.
func (c *WebAPIClient) getAttempt(ctx context.Context, path string, allowRetry, authRetry bool) ([]byte, error) {
	delay, slot, err := c.reserve(modeOf(ctx))
	if err != nil {
		return nil, err
	}
	logWebAPIRequest(ctx, http.MethodGet, path)
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			c.releaseSlot(slot)
			return nil, ctx.Err()
		}
	}
	token, err := c.tokenFor(ctx, path)
	if err != nil {
		c.releaseSlot(slot)
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+c.withMarket(path), nil)
	if err != nil {
		c.releaseSlot(slot)
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		if requestNeverSent(err) {
			c.releaseSlot(slot)
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := readSpotifyBody(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := retryAfterDuration(resp.Header.Get("Retry-After"))
		rl := c.block(wait, spotifyReason(data))
		if !allowRetry || wait > maxRetryAfter {
			return nil, rl
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return c.getAttempt(ctx, path, false, authRetry)
	}
	if resp.StatusCode == http.StatusUnauthorized && authRetry && c.dropRejectedToken(token) {
		return c.getAttempt(ctx, path, allowRetry, false)
	}
	if resp.StatusCode >= 300 {
		return nil, &WebAPIStatusError{
			StatusCode: resp.StatusCode,
			Path:       path, Status: resp.Status, Message: strings.TrimSpace(string(data)),
		}
	}
	return data, nil
}

// SetTokenInvalidator registers the call that drops a token Spotify
// rejected with 401 (AuthManager.InvalidateToken). Without it a 401 is
// returned as is.
func (c *WebAPIClient) SetTokenInvalidator(fn func(token string)) {
	c.mu.Lock()
	c.invalidateToken = fn
	c.mu.Unlock()
}

// dropRejectedToken invalidates a token after a 401 (revoked before its
// regular expiry, audit FINDING-009) and reports whether a retry with a
// fresh one makes sense.
func (c *WebAPIClient) dropRejectedToken(token string) bool {
	c.mu.Lock()
	invalidate := c.invalidateToken
	c.mu.Unlock()
	if invalidate == nil {
		return false
	}
	log.Printf("spotify: web api rejected the access token (401); fetching a fresh one once")
	invalidate(token)
	return true
}

// requestNeverSent reports whether a transport error proves the request
// never reached Spotify: name resolution or connection setup failed. Any
// later failure (TLS, timeout, reset) may have reached Spotify's servers
// and keeps counting against the budget.
func requestNeverSent(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// WebAPIStatusError preserves the HTTP code without relying on Spotify's
// free-form error body. Callers can distinguish an access restriction from a
// temporary failure, but the token is never part of the error.
type WebAPIStatusError struct {
	StatusCode int
	Path       string
	Status     string
	Message    string
}

func (e *WebAPIStatusError) Error() string {
	return fmt.Sprintf("spotify Web API %s returned %s: %s", e.Path, e.Status, e.Message)
}

func IsPlaylistAccessForbidden(err error) bool {
	var rejected *WebAPIStatusError
	return errors.As(err, &rejected) && rejected.StatusCode == http.StatusForbidden
}

// SetUserTokenSource sets the account's token source for account-bound
// requests (see tokenFor); without it every request uses tokenSource.
func (c *WebAPIClient) SetUserTokenSource(source func(ctx context.Context) (string, error)) {
	c.mu.Lock()
	c.userTokenSource = source
	c.mu.Unlock()
}

// SetMarket sets the country (ISO 3166-1 alpha-2) added to catalog requests.
func (c *WebAPIClient) SetMarket(country string) {
	country = strings.ToUpper(strings.TrimSpace(country))
	if len(country) != 2 {
		country = ""
	}
	c.mu.Lock()
	c.market = country
	c.mu.Unlock()
}

// tokenFor picks the token: the account's for /me/... (Connect devices,
// transfer), the account's first for playlists (private and collaborative
// ones need it; public ones fall back to the app token), else the catalog
// token.
func (c *WebAPIClient) tokenFor(ctx context.Context, path string) (string, error) {
	c.mu.Lock()
	user := c.userTokenSource
	c.mu.Unlock()
	switch {
	case user == nil:
	case strings.HasPrefix(path, "/me"):
		return user(ctx)
	case strings.HasPrefix(path, "/playlists/"):
		if token, err := user(ctx); err == nil {
			return token, nil
		}
	}
	return c.tokenSource(ctx)
}

// withMarket adds the market to catalog paths that take one (not /me/...,
// not GET /artists/{id}); with an account token Spotify uses the account's
// country anyway.
func (c *WebAPIClient) withMarket(path string) string {
	c.mu.Lock()
	market := c.market
	c.mu.Unlock()
	if market == "" || strings.HasPrefix(path, "/me") || strings.Contains(path, "market=") || artistOnlyPath.MatchString(path) {
		return path
	}
	if strings.Contains(path, "?") {
		return path + "&market=" + market
	}
	return path + "?market=" + market
}

var artistOnlyPath = regexp.MustCompile(`^/artists/[^/?]+(\?|$)`)

// logWebAPIRequest logs each counted request (at most the day budget, 80 by
// default), so the log shows what spent the budget.
func logWebAPIRequest(ctx context.Context, method, path string) {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	log.Printf("spotify: web api %s %s (%s)", method, path, modeOf(ctx))
}

// spotifyReason extracts error.reason from a 429 body ("QUOTA_EXCEEDED").
// requestJSONWithRetry is the write-capable sibling of getWithRetry. Playback
// recovery uses it only for Spotify's transfer-playback endpoint; it deliberately
// shares the same request budget, Retry-After handling and token source as the
// catalog client so a recovery tap can never bypass the box's API safeguards.
func (c *WebAPIClient) requestJSONWithRetry(ctx context.Context, method, path string, body any, allowRetry bool) ([]byte, error) {
	delay, slot, err := c.reserve(modeOf(ctx))
	if err != nil {
		return nil, err
	}
	logWebAPIRequest(ctx, method, path)
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			c.releaseSlot(slot)
			return nil, ctx.Err()
		}
	}
	token, err := c.tokenFor(ctx, path)
	if err != nil {
		c.releaseSlot(slot)
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		raw, marshalErr := json.Marshal(body)
		if marshalErr != nil {
			c.releaseSlot(slot)
			return nil, marshalErr
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		c.releaseSlot(slot)
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if requestNeverSent(err) {
			c.releaseSlot(slot)
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := readSpotifyBody(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := retryAfterDuration(resp.Header.Get("Retry-After"))
		rl := c.block(wait, spotifyReason(data))
		if !allowRetry || wait > maxRetryAfter {
			return nil, rl
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return c.requestJSONWithRetry(ctx, method, path, body, false)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("spotify Web API %s %s returned %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	return data, nil
}

// PlaybackDevice is the small subset of GET /me/player/devices needed to
// identify this MuPiBox after go-librespot has restarted.
type PlaybackDevice struct {
	ID           string `json:"id"`
	IsActive     bool   `json:"is_active"`
	IsRestricted bool   `json:"is_restricted"`
	Name         string `json:"name"`
	Type         string `json:"type"`
}

// PlaybackDevices returns the account's currently visible Spotify Connect
// devices. Device IDs are intentionally not persisted: Spotify does not
// guarantee that they stay stable forever.
func (c *WebAPIClient) PlaybackDevices(ctx context.Context) ([]PlaybackDevice, error) {
	var payload struct {
		Devices []PlaybackDevice `json:"devices"`
	}
	if err := c.get(ctx, "/me/player/devices", &payload); err != nil {
		return nil, err
	}
	return payload.Devices, nil
}

// TransferPlayback selects one Connect device without starting arbitrary old
// playback. The caller starts the exact requested MuPiBox title afterwards.
func (c *WebAPIClient) TransferPlayback(ctx context.Context, deviceID string, play bool) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errors.New("spotify playback device id is empty")
	}
	_, err := c.requestJSONWithRetry(ctx, http.MethodPut, "/me/player", map[string]any{
		"device_ids": []string{deviceID},
		"play":       play,
	}, true)
	return err
}

func spotifyReason(body []byte) string {
	var b struct {
		Error struct {
			Reason string `json:"reason"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &b) != nil {
		return ""
	}
	return strings.TrimSpace(b.Error.Reason)
}

// BlockReason is the reason Spotify gave for the current block ("" if none or
// unknown).
func (c *WebAPIClient) BlockReason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blockedUntil.After(c.now()) {
		return c.blockReason
	}
	return ""
}

// RestoreBlockReason re-applies a persisted reason together with RestoreBlock.
func (c *WebAPIClient) RestoreBlockReason(reason string) {
	c.mu.Lock()
	c.blockReason = reason
	c.mu.Unlock()
}

// retryAfterDuration parses a Retry-After header in seconds. A missing or
// malformed value blocks for defaultRateLimitBlock rather than retrying
// immediately, which would just burn more of the quota.
// maxSpotifyResponseBytes bounds a Web API/token response. Real pages are
// well below 1 MiB; the bound only keeps a broken or hostile response from
// filling the Pi's memory, like the limits on every other provider.
const maxSpotifyResponseBytes = 8 << 20

func readSpotifyBody(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxSpotifyResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSpotifyResponseBytes {
		return nil, fmt.Errorf("spotify response exceeds %d bytes", maxSpotifyResponseBytes)
	}
	return data, nil
}

func retryAfterDuration(header string) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || seconds < 0 {
		return defaultRateLimitBlock
	}
	return time.Duration(seconds) * time.Second
}

func (c *WebAPIClient) SearchCatalog(ctx context.Context, query string, limit int) (CatalogSearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return CatalogSearchResult{}, errors.New("spotify search query is empty")
	}
	if limit < 1 {
		limit = 6
	}
	if limit > 10 {
		limit = 10
	}
	var payload struct {
		Artists struct {
			Items []CatalogArtist `json:"items"`
		} `json:"artists"`
		Albums struct {
			Items []CatalogAlbum `json:"items"`
		} `json:"albums"`
		Playlists struct {
			Items []CatalogPlaylist `json:"items"`
		} `json:"playlists"`
		Shows struct {
			Items []CatalogShow `json:"items"`
		} `json:"shows"`
	}
	path := "/search?q=" + url.QueryEscape(query) + "&type=artist,album,playlist,show&limit=" + strconv.Itoa(limit)
	if err := c.get(ctx, path, &payload); err != nil {
		return CatalogSearchResult{}, err
	}
	return CatalogSearchResult{
		Artists: payload.Artists.Items, Albums: payload.Albums.Items, Playlists: payload.Playlists.Items, Shows: payload.Shows.Items,
	}, nil
}

func (c *WebAPIClient) GetArtist(ctx context.Context, id string) (CatalogArtist, error) {
	var a CatalogArtist
	err := c.get(ctx, "/artists/"+url.PathEscape(id), &a)
	return a, err
}

// CatalogTrackFull is a track with the album it belongs to.
type CatalogTrackFull struct {
	CatalogTrack
	Album CatalogAlbum `json:"album"`
}

// GetTrack fetches a single track (one request); used to learn which album a
// track belongs to.
func (c *WebAPIClient) GetTrack(ctx context.Context, id string) (CatalogTrackFull, error) {
	var t CatalogTrackFull
	err := c.get(ctx, "/tracks/"+url.PathEscape(id), &t)
	return t, err
}

func (c *WebAPIClient) GetAlbum(ctx context.Context, id string) (CatalogAlbum, error) {
	var a CatalogAlbum
	err := c.get(ctx, "/albums/"+url.PathEscape(id), &a)
	return a, err
}

// GetPlaylist fetches only the fields MuPiBox needs (name/images/uri/id),
// never full track contents -- see GetPlaylistTracks for that.
func (c *WebAPIClient) GetPlaylist(ctx context.Context, id string) (CatalogPlaylist, error) {
	var p CatalogPlaylist
	err := c.get(ctx, "/playlists/"+url.PathEscape(id)+"?fields=id,name,uri,images", &p)
	return p, err
}

func (c *WebAPIClient) GetShow(ctx context.Context, id string) (CatalogShow, error) {
	var show CatalogShow
	err := c.get(ctx, "/shows/"+url.PathEscape(id), &show)
	return show, err
}

type paginatedAlbums struct {
	Items []CatalogAlbum `json:"items"`
	Next  *string        `json:"next"`
	// Total is the number of albums Spotify knows for the artist, delivered
	// with every page for free (no extra request).
	Total int `json:"total"`
}

// GetArtistAlbums returns the artist's albums and singles (not
// compilations/appearances), deduplicated by name+release_date since
// Spotify lists region-specific re-releases as separate entries.
func (c *WebAPIClient) GetArtistAlbums(ctx context.Context, id string) ([]CatalogAlbum, error) {
	// Spotify currently caps Get Artist's Albums at 10 items per page.
	// Album tracks and playlist tracks still allow larger page sizes.
	path := fmt.Sprintf("/artists/%s/albums?include_groups=album,single&limit=10", url.PathEscape(id))
	var out []CatalogAlbum
	seen := map[string]bool{}
	for path != "" && len(out) < maxPaginatedItems {
		var page paginatedAlbums
		if err := c.get(ctx, path, &page); err != nil {
			return nil, err
		}
		for _, album := range page.Items {
			key := album.Name + "|" + album.ReleaseDate
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, album)
		}
		path = nextPath(page.Next)
	}
	return out, nil
}

// ArtistAlbumsFirstPath is the request path of an artist's first album page
// (Spotify caps this endpoint at 10 items per page).
func ArtistAlbumsFirstPath(id string) string {
	return fmt.Sprintf("/artists/%s/albums?include_groups=album,single&limit=10", url.PathEscape(id))
}

// GetAlbumsPage fetches one page of an artist's albums (path from
// ArtistAlbumsFirstPath or a previous call's next value) and returns the
// path of the following page ("" after the last one) and the artist's total
// album count as reported by Spotify (0 if absent). It lets callers crawl a
// large artist page by page and persist progress instead of losing
// everything to one failed request in the middle.
func (c *WebAPIClient) GetAlbumsPage(ctx context.Context, path string) (albums []CatalogAlbum, next string, total int, err error) {
	var page paginatedAlbums
	if err := c.get(ctx, path, &page); err != nil {
		return nil, "", 0, err
	}
	return page.Items, nextPath(page.Next), page.Total, nil
}

type paginatedTracks struct {
	Items []CatalogTrack `json:"items"`
	Next  *string        `json:"next"`
}

func (c *WebAPIClient) GetAlbumTracks(ctx context.Context, id string) ([]CatalogTrack, error) {
	path := fmt.Sprintf("/albums/%s/tracks?limit=50", url.PathEscape(id))
	var out []CatalogTrack
	for path != "" && len(out) < maxPaginatedItems {
		var page paginatedTracks
		if err := c.get(ctx, path, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		path = nextPath(page.Next)
	}
	return out, nil
}

type paginatedEpisodes struct {
	Items []CatalogEpisode `json:"items"`
	Next  *string          `json:"next"`
	Total int              `json:"total"`
}

// showEpisodesPageSize is the page size of GET /shows/{id}/episodes.
const showEpisodesPageSize = 50

// playableEpisode drops entries without identity and ones Spotify marks as
// not playable.
func playableEpisode(episode CatalogEpisode) bool {
	if episode.ID == "" || episode.URI == "" || episode.Name == "" {
		return false
	}
	return episode.IsPlayable == nil || *episode.IsPlayable
}

// ShowEpisodesPage is one page of a show's episodes in Spotify's order.
type ShowEpisodesPage struct {
	Episodes   []CatalogEpisode
	Total      int  // Spotify's episode count of the show
	More       bool // another page follows
	NextOffset int  // offset of the next page (counts unplayable entries too)
}

// GetShowEpisodesPage returns one page (showEpisodesPageSize episodes from
// offset): one request, for updating a cached episode list.
func (c *WebAPIClient) GetShowEpisodesPage(ctx context.Context, id string, offset int) (ShowEpisodesPage, error) {
	var page paginatedEpisodes
	path := fmt.Sprintf("/shows/%s/episodes?limit=%d&offset=%d", url.PathEscape(id), showEpisodesPageSize, offset)
	if err := c.get(ctx, path, &page); err != nil {
		return ShowEpisodesPage{}, err
	}
	out := ShowEpisodesPage{Total: page.Total, More: nextPath(page.Next) != "", NextOffset: offset + len(page.Items)}
	for _, episode := range page.Items {
		if playableEpisode(episode) {
			out.Episodes = append(out.Episodes, episode)
		}
	}
	return out, nil
}

// GetShowEpisodes returns the playable episode catalog of one Spotify show.
// The connected user's market is inferred by Spotify from the user token.
func (c *WebAPIClient) GetShowEpisodes(ctx context.Context, id string) ([]CatalogEpisode, error) {
	path := fmt.Sprintf("/shows/%s/episodes?limit=%d", url.PathEscape(id), showEpisodesPageSize)
	var out []CatalogEpisode
	for path != "" && len(out) < maxPaginatedItems {
		var page paginatedEpisodes
		if err := c.get(ctx, path, &page); err != nil {
			return nil, err
		}
		for _, episode := range page.Items {
			if !playableEpisode(episode) {
				continue
			}
			out = append(out, episode)
			if len(out) >= maxPaginatedItems {
				break
			}
		}
		path = nextPath(page.Next)
	}
	return out, nil
}

// playlistTrackItem reads both response shapes: since the February 2026 Web
// API change GET /playlists/{id}/items returns the track under "item" (the
// old "track" field is kept for backward compatibility).
type playlistTrackItem struct {
	Item    *CatalogTrack `json:"item"`
	Track   *CatalogTrack `json:"track"`
	AddedAt string        `json:"added_at"`
}

// PlaylistTrackEntry retains Spotify's per-occurrence added_at timestamp.
// Tracks may appear more than once in a playlist; URI alone is not a unique key.
type PlaylistTrackEntry struct {
	Track   CatalogTrack
	AddedAt string
}

func (i playlistTrackItem) track() *CatalogTrack {
	if i.Item != nil {
		return i.Item
	}
	return i.Track
}

type paginatedPlaylistTracks struct {
	Items []playlistTrackItem `json:"items"`
	Next  *string             `json:"next"`
}

// WithPlaylistPreview returns at most the first two pages for an interactive
// catalog browse. The remaining pages are fetched by the paced background
// completion, so even API-only mode never blocks the touchscreen for a
// 1,000-track listing or exhausts its 30-second request budget in a tap.
type playlistPreviewKey struct{}

func WithPlaylistPreview(ctx context.Context) context.Context {
	return context.WithValue(ctx, playlistPreviewKey{}, true)
}

func isPlaylistPreview(ctx context.Context) bool {
	value, _ := ctx.Value(playlistPreviewKey{}).(bool)
	return value
}

// playlistTracksPageLimit caps only playlist listings, without altering
// artist/album/show pagination limits. Spotify's playlist endpoint allows
// 50 items per request under the post-February-2026 rules.
const playlistTracksPageLimit = 20 // 1,000 playlist positions

// GetPlaylistTracks lists a playlist's tracks via GET /playlists/{id}/items
// (the /tracks path was replaced in February 2026). Spotify only serves this
// for playlists the connected account owns or collaborates on; anything else
// fails with 403, which callers surface like any other API error.
// GetPlaylistSnapshot reads Spotify's lightweight revision ID for playlists
// accessible to the account. A matching revision lets the background cache
// renewal skip up to 20 track-page requests.
func (c *WebAPIClient) GetPlaylistSnapshot(ctx context.Context, id string) (string, error) {
	var info struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := c.get(ctx, fmt.Sprintf("/playlists/%s?fields=snapshot_id", url.PathEscape(id)), &info); err != nil {
		return "", err
	}
	if info.SnapshotID == "" {
		return "", errors.New("Spotify playlist response lacks snapshot_id")
	}
	return info.SnapshotID, nil
}

func (c *WebAPIClient) GetPlaylistTracks(ctx context.Context, id string) ([]CatalogTrack, error) {
	tracks, _, err := c.GetPlaylistTracksDetailed(ctx, id)
	return tracks, err
}

// GetPlaylistTracksDetailed reports whether the server's final next pointer
// was exhausted. A list capped at 1,000 MUST NOT be marked complete.
// Pagination is based on page slots, not playable item count (deleted /
// episode entries can be null). Failures on any page discard the partial
// result, keeping the previous cache unchanged.
func (c *WebAPIClient) GetPlaylistTracksDetailed(ctx context.Context, id string) ([]CatalogTrack, bool, error) {
	path := fmt.Sprintf("/playlists/%s/items?limit=50&fields=next,items(item(id,name,uri,duration_ms,track_number,disc_number,artists),track(id,name,uri,duration_ms,track_number,disc_number,artists))", url.PathEscape(id))
	var out []CatalogTrack
	for pageNumber := 0; pageNumber < playlistTracksPageLimit; pageNumber++ {
		if pageNumber >= 2 && isPlaylistPreview(ctx) {
			return out, false, nil
		}
		var page paginatedPlaylistTracks
		for {
			err := c.get(ctx, path, &page)
			if err == nil {
				break
			}
			limit, rateLimited := IsRateLimited(err)
			// Only a background playlist completion is allowed to wait for
			// the 30 s window. Hour/day budgets and Spotify 429 MUST still
			// abort immediately. Never block a touch request for minutes.
			if !isBackground(ctx) || !rateLimited || !limit.Local ||
				limit.Reason != "window" || limit.RetryAfter() > 31*time.Second {
				return nil, false, err
			}
			wait := limit.RetryAfter() + 50*time.Millisecond
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		if len(page.Items) == 0 && page.Next != nil && *page.Next != "" {
			return nil, false, fmt.Errorf("spotify playlist %s returned an empty page with a next pointer", id)
		}
		for _, item := range page.Items {
			if t := item.track(); t != nil && t.ID != "" {
				out = append(out, *t)
			}
		}
		if page.Next == nil || *page.Next == "" {
			return out, true, nil
		}
		path = nextPath(page.Next)
		if path == "" {
			return nil, false, fmt.Errorf("spotify playlist %s returned an invalid next pointer", id)
		}
	}
	return out, false, nil
}

// SortPlaylistTrackEntries sorts by actual added_at, keeping original order
// for ties and missing dates, and preserving duplicate track occurrences.
func SortPlaylistTrackEntries(entries []PlaylistTrackEntry, mode string) ([]CatalogTrack, error) {
	if mode != "added_desc" && mode != "added_asc" {
		return nil, fmt.Errorf("invalid playlist ordering %q", mode)
	}
	if len(entries) == 0 {
		return nil, errors.New("spotify playlist has no playable tracks")
	}
	type item struct {
		track CatalogTrack
		at    time.Time
		valid bool
	}
	ordered := make([]item, 0, len(entries))
	dated := 0
	for _, e := range entries {
		when, err := time.Parse(time.RFC3339Nano, e.AddedAt)
		valid := err == nil && !when.IsZero()
		if valid {
			dated++
		}
		ordered = append(ordered, item{e.Track, when, valid})
	}
	if dated == 0 {
		return nil, errors.New("Spotify did not provide added_at for this playlist")
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].valid != ordered[j].valid {
			return ordered[i].valid
		}
		if !ordered[i].valid {
			return false
		}
		if mode == "added_desc" {
			return ordered[i].at.After(ordered[j].at)
		}
		return ordered[i].at.Before(ordered[j].at)
	})
	out := make([]CatalogTrack, 0, len(ordered))
	for _, e := range ordered {
		out = append(out, e.track)
	}
	return out, nil
}

// StartPlaybackURIs explicitly targets this MuPiBox, never the current
// active Connect device (which may be somebody's phone).
func (c *WebAPIClient) StartPlaybackURIs(ctx context.Context, deviceID string, uris []string) error {
	if strings.TrimSpace(deviceID) == "" || len(uris) == 0 {
		return errors.New("Spotify device and tracks are required")
	}
	_, err := c.requestJSONWithRetry(ctx, http.MethodPut, "/me/player/play?device_id="+url.QueryEscape(deviceID), map[string]any{"uris": uris}, true)
	return err
}

// GetPlaylistTrackEntries reads the actual per-playlist added_at (not the
// MuPiBox tile creation date or the album release date), with full pagination.
func (c *WebAPIClient) GetPlaylistTrackEntries(ctx context.Context, id string) ([]PlaylistTrackEntry, error) {
	path := fmt.Sprintf("/playlists/%s/items?limit=50&fields=next,items(added_at,item(id,name,uri,duration_ms,track_number,disc_number,artists),track(id,name,uri,duration_ms,track_number,disc_number,artists))", url.PathEscape(id))
	var out []PlaylistTrackEntry
	for path != "" && len(out) < maxPaginatedItems {
		var page paginatedPlaylistTracks
		if err := c.get(ctx, path, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			// The track is null for local files/removed tracks/podcast episodes
			// mixed into a playlist -- skip rather than surface a blank row.
			if t := item.track(); t != nil && t.ID != "" {
				out = append(out, PlaylistTrackEntry{Track: *t, AddedAt: item.AddedAt})
			}
		}
		if len(out) >= maxPaginatedItems && page.Next != nil {
			return nil, fmt.Errorf("spotify playlist %s exceeds metadata pagination limit", id)
		}
		path = nextPath(page.Next)
	}
	return out, nil
}

// nextPath converts the Web API's absolute "next" URL into the path+query
// form c.get expects (it always prefixes webAPIBase itself).
func nextPath(next *string) string {
	if next == nil || *next == "" {
		return ""
	}
	u, err := url.Parse(*next)
	if err != nil {
		return ""
	}
	p := u.Path
	p = strings.TrimPrefix(p, "/v1")
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p
}
