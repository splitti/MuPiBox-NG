package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"mupibox/internal/providers/spotify"
)

// The box's own Web API request budget: persisted limits and request history
// (spotify_metadata_cache "ratelimit/limits" and "ratelimit/usage"), shown and
// adjustable in the admin interface. See internal/providers/spotify/limits.go.

const (
	limitsCacheType    = "ratelimit"
	limitsCacheID      = "limits"
	usageCacheID       = "usage"
	blockCacheID       = "block" // Spotify 429 window
	legacyBlockCacheID = "webapi"
	lastLimitCacheID   = "last429"
	blockReasonCacheID = "block_reason"
	quotaReason        = "QUOTA_EXCEEDED"
)

const clientKeyCacheID = "client"

// clientKey identifies the Spotify app (client id) the stored limits belong
// to, without keeping the id itself.
func (a *API) clientKey() string {
	if a.SpotifyAuth == nil || a.SpotifyAuth.ClientID() == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(a.SpotifyAuth.ClientID()))
	return hex.EncodeToString(sum[:8])
}

// adoptSpotifyClient ties the stored request history and 429 window to the
// current app. Spotify's limit belongs to the app (client id), so when the id
// changes the old app's block and counters no longer apply and are dropped.
// The first run after an upgrade adopts the current id (the old data carried
// no id).
func (a *API) adoptSpotifyClient() {
	if a.Store == nil || a.SpotifyWebAPI == nil {
		return
	}
	current := a.clientKey()
	if current == "" {
		return
	}
	stored, found, _, err := a.Store.GetSpotifyCache(limitsCacheType, clientKeyCacheID)
	if err != nil {
		return
	}
	if found && stored != current {
		if a.quotaBlockActive() {
			// Since July 2026 the development-mode quota belongs to the
			// developer ACCOUNT and is shared by all its client ids; a new id
			// says nothing about a new account, so this lockout stays.
			log.Printf("spotify: client id changed, keeping the QUOTA_EXCEEDED lockout (the quota is per developer account)")
		} else {
			log.Printf("spotify: client id changed, dropping the previous app's rate-limit window and counters")
			a.dropSpotifyLimitState()
		}
	}
	if !found || stored != current {
		_ = a.Store.SetSpotifyCache(limitsCacheType, clientKeyCacheID, current, crawlStateTTL)
	}
}

// quotaBlockActive: an open lockout that Spotify itself labelled
// QUOTA_EXCEEDED, live or persisted.
func (a *API) quotaBlockActive() bool {
	if a.SpotifyWebAPI != nil && a.SpotifyWebAPI.BlockReason() == quotaReason {
		return true
	}
	raw, found, stale, err := a.Store.GetSpotifyCache(limitsCacheType, blockReasonCacheID)
	if err != nil || !found || stale || raw != quotaReason {
		return false
	}
	for _, id := range []string{blockCacheID, legacyBlockCacheID} {
		if rawUntil, ok, st, err := a.Store.GetSpotifyCache(limitsCacheType, id); err == nil && ok && !st {
			if until, perr := time.Parse(time.RFC3339Nano, rawUntil); perr == nil && until.After(time.Now()) {
				return true
			}
		}
	}
	return false
}

// dropSpotifyLimitState clears the live and the persisted 429 window and
// request counters.
func (a *API) dropSpotifyLimitState() {
	a.SpotifyWebAPI.ClearBlock()
	expired := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	_ = a.Store.SetSpotifyCache(limitsCacheType, blockCacheID, expired, time.Minute)
	_ = a.Store.SetSpotifyCache(limitsCacheType, legacyBlockCacheID, expired, time.Minute)
	_ = a.Store.SetSpotifyCache(limitsCacheType, blockReasonCacheID, "", time.Minute)
	if encoded, err := json.Marshal(spotify.UsageState{}); err == nil {
		_ = a.Store.SetSpotifyCacheQuiet(limitsCacheType, usageCacheID, string(encoded), crawlStateTTL)
	}
}

// WireSpotifyLimits restores the persisted limits and request history into the
// Web API client and keeps the history persisted. Call once at start.
func (a *API) WireSpotifyLimits() {
	if a.SpotifyWebAPI == nil || a.Store == nil {
		return
	}
	a.adoptSpotifyClient()
	if raw, found, _, err := a.Store.GetSpotifyCache(limitsCacheType, limitsCacheID); err == nil && found {
		var l spotify.Limits
		if json.Unmarshal([]byte(raw), &l) == nil && !l.IsOldDefault() {
			if err := a.SpotifyWebAPI.SetLimits(l); err != nil {
				log.Printf("spotify: ignoring invalid stored request limits: %v", err)
			}
		}
	}
	if raw, found, _, err := a.Store.GetSpotifyCache(limitsCacheType, usageCacheID); err == nil && found {
		var st spotify.UsageState
		if json.Unmarshal([]byte(raw), &st) == nil {
			a.SpotifyWebAPI.RestoreUsage(st)
		}
	}
	a.SpotifyWebAPI.SetUsageHook(a.saveSpotifyUsage)
	a.startCacheRetention()

	// A Spotify 429 window (Retry-After can be many hours) must survive
	// restarts and reboots: asking again right after boot would only hit the
	// limit again and prolong it.
	if raw, found, _, err := a.Store.GetSpotifyCache(limitsCacheType, lastLimitCacheID); err == nil && found {
		var ev spotify.LimitEvent
		if json.Unmarshal([]byte(raw), &ev) == nil {
			a.lastLimitMu.Lock()
			a.lastLimit = &ev
			a.lastLimitMu.Unlock()
		}
	}
	a.SpotifyWebAPI.SetRateLimitHook(func(until time.Time) {
		if err := a.Store.SetSpotifyCache(limitsCacheType, blockCacheID, until.UTC().Format(time.RFC3339Nano), time.Until(until)+time.Minute); err != nil {
			log.Printf("spotify: persisting rate-limit window failed: %v", err)
		}
		reason := a.SpotifyWebAPI.BlockReason()
		_ = a.Store.SetSpotifyCache(limitsCacheType, blockReasonCacheID, reason, time.Until(until)+time.Minute)
		log.Printf("spotify: Web API rate limited until %s (reason %q); no Web API requests until then", until.Format(time.RFC3339), reason)
		a.FlushSpotifyUsage()
		a.learnFromSpotifyLimit()
	})
	// legacyBlockCacheID: the key an earlier version stored the window under;
	// still read so an upgrade never forgets an open 429 window.
	for _, id := range []string{blockCacheID, legacyBlockCacheID} {
		if raw, found, stale, err := a.Store.GetSpotifyCache(limitsCacheType, id); err == nil && found && !stale {
			if until, perr := time.Parse(time.RFC3339Nano, raw); perr == nil && until.After(time.Now()) {
				a.SpotifyWebAPI.RestoreBlock(until)
				if rawReason, ok, st, err := a.Store.GetSpotifyCache(limitsCacheType, blockReasonCacheID); err == nil && ok && !st {
					a.SpotifyWebAPI.RestoreBlockReason(rawReason)
				}
				log.Printf("spotify: Web API rate-limit window restored, blocked until %s", until.Format(time.RFC3339))
			}
		}
	}
}

func (a *API) saveSpotifyUsage(st spotify.UsageState) {
	if encoded, err := json.Marshal(st); err == nil {
		_ = a.Store.SetSpotifyCacheQuiet(limitsCacheType, usageCacheID, string(encoded), crawlStateTTL)
	}
}

// FlushSpotifyUsage persists the current request history (shutdown).
func (a *API) FlushSpotifyUsage() {
	if a.SpotifyWebAPI != nil && a.Store != nil {
		a.saveSpotifyUsage(a.SpotifyWebAPI.UsageState())
	}
}

// learnFromSpotifyLimit records what the box had sent when Spotify said 429
// and lowers its own limits to 60 % of that (never raises them): the real
// quota is not documented, so every lockout is information. The lowered limits
// are persisted; "Standardwerte" resets them.
func (a *API) learnFromSpotifyLimit() {
	ev := a.SpotifyWebAPI.LastLimitEvent()
	if ev == nil || a.Store == nil {
		return
	}
	if encoded, err := json.Marshal(ev); err == nil {
		_ = a.Store.SetSpotifyCache(limitsCacheType, lastLimitCacheID, string(encoded), crawlStateTTL)
	}
	a.lastLimitMu.Lock()
	a.lastLimit = ev
	a.lastLimitMu.Unlock()
	l := a.SpotifyWebAPI.Limits()
	lower := func(cur, seen, floor int) int {
		if seen <= 0 {
			return cur
		}
		if target := seen * 6 / 10; target < cur {
			if target < floor {
				target = floor
			}
			if target < cur {
				return target
			}
		}
		return cur
	}
	n := l
	n.PerWindow = lower(l.PerWindow, ev.Window, 3)
	n.PerHour = lower(l.PerHour, ev.Hour, 20)
	n.PerDay = lower(l.PerDay, ev.Day, 60)
	if n.PerHour < n.PerWindow {
		n.PerHour = n.PerWindow
	}
	if n.PerDay < n.PerHour {
		n.PerDay = n.PerHour
	}
	if n == l {
		return
	}
	if err := a.SpotifyWebAPI.SetLimits(n); err != nil {
		log.Printf("spotify: could not lower limits after 429: %v", err)
		return
	}
	if encoded, err := json.Marshal(n); err == nil {
		_ = a.Store.SetSpotifyCache(limitsCacheType, limitsCacheID, string(encoded), crawlStateTTL)
	}
	log.Printf("spotify: Spotify answered 429 after %d requests in 30 s / %d in 1 h / %d in 24 h; own limits lowered to %d / %d / %d", ev.Window, ev.Hour, ev.Day, n.PerWindow, n.PerHour, n.PerDay)
}

type spotifyLimitsResponse struct {
	Limits              spotify.Limits      `json:"limits"`
	Defaults            spotify.Limits      `json:"defaults"`
	Usage               spotify.Usage       `json:"usage"`
	SpotifyBlockedUntil string              `json:"spotify_blocked_until,omitempty"`
	SpotifyBlockReason  string              `json:"spotify_block_reason,omitempty"`
	LocalBlockedUntil   string              `json:"local_blocked_until,omitempty"`
	SlowdownFactor      float64             `json:"slowdown_factor"`
	CrawlQueued         int                 `json:"crawl_queued"`
	Metadata            spotifyEmbedView    `json:"metadata"`
	LastLimit           *spotify.LimitEvent `json:"last_limit,omitempty"`
}

func (a *API) spotifyLimitsView() spotifyLimitsResponse {
	c := a.SpotifyWebAPI
	resp := spotifyLimitsResponse{Limits: c.Limits(), Defaults: spotify.DefaultLimits(), Usage: c.Usage(), SlowdownFactor: c.SlowdownFactor()}
	if until := c.BlockedUntil(); !until.IsZero() {
		resp.SpotifyBlockedUntil = until.UTC().Format(time.RFC3339)
		resp.SpotifyBlockReason = c.BlockReason()
	}
	if until := c.LocalBlockedUntil(); !until.IsZero() {
		resp.LocalBlockedUntil = until.UTC().Format(time.RFC3339)
	}
	a.crawl.mu.Lock()
	resp.CrawlQueued = len(a.crawl.queued)
	a.crawl.mu.Unlock()
	resp.Metadata = a.spotifyEmbedView()
	a.lastLimitMu.Lock()
	resp.LastLimit = a.lastLimit
	a.lastLimitMu.Unlock()
	return resp
}

func (a *API) registerSpotifyLimitRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/spotify/limits", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyWebAPI == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api unavailable"))
			return
		}
		jsonResponse(w, http.StatusOK, a.spotifyLimitsView())
	})
	// Manual release, for a block that belonged to another Spotify app (e.g.
	// after registering a new app whose client id was entered before this
	// version tracked the id). If Spotify still limits the app it answers 429
	// again and the window reopens.
	mux.HandleFunc("POST /api/admin/spotify/limits/reset-block", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyWebAPI == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api unavailable"))
			return
		}
		a.dropSpotifyLimitState()
		jsonResponse(w, http.StatusOK, a.spotifyLimitsView())
	})
	mux.HandleFunc("PUT /api/admin/spotify/limits", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyWebAPI == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api unavailable"))
			return
		}
		var l spotify.Limits
		if err := decode(w, r, &l); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.SpotifyWebAPI.SetLimits(l); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		encoded, _ := json.Marshal(l)
		if err := a.Store.SetSpotifyCache(limitsCacheType, limitsCacheID, string(encoded), crawlStateTTL); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.spotifyLimitsView())
	})
}
