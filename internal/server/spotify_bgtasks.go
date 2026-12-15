package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"mupibox/internal/providers/spotify"
)

// Stale-while-revalidate for Spotify catalog data.
//
// A cache entry past its TTL is still served immediately (the old data is
// almost always still right: album track lists, cover, name). The refresh
// runs afterwards in the background, slowly (the Web API client's background
// gap) and only while nobody is using the box. A tap therefore never waits
// for Spotify just because a TTL ran out, and never causes a request burst
// when many entries expire at once.

// bgTaskQueue runs deduplicated background tasks one at a time.
type bgTaskQueue struct {
	mu      sync.Mutex
	keys    []string
	tasks   map[string]func(context.Context) error
	wake    chan struct{}
	started bool
}

// enqueueBackground schedules fn once per key (a second enqueue of a queued or
// running key is ignored). fn runs with the background priority context.
func (a *API) enqueueBackground(key string, fn func(context.Context) error) {
	if !a.spotifyUseAllowed() {
		return
	}
	q := &a.bg
	q.mu.Lock()
	if q.tasks == nil {
		q.tasks = map[string]func(context.Context) error{}
		q.wake = make(chan struct{}, 1)
	}
	if _, queued := q.tasks[key]; queued {
		q.mu.Unlock()
		return
	}
	q.tasks[key] = fn
	q.keys = append(q.keys, key)
	start := !q.started
	q.started = true
	wake := q.wake
	q.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
	if start {
		a.runBackground(a.bgWorker)
	}
}

func (a *API) bgWorker(ctx context.Context) {
	ctx = spotify.WithBackground(ctx)
	q := &a.bg
	q.mu.Lock()
	wake := q.wake
	q.mu.Unlock()
	for {
		q.mu.Lock()
		var key string
		var fn func(context.Context) error
		if len(q.keys) > 0 {
			key = q.keys[0]
			q.keys = q.keys[1:]
			fn = q.tasks[key]
		}
		q.mu.Unlock()
		if fn == nil {
			select {
			case <-wake:
				continue
			case <-ctx.Done():
				return
			}
		}
		jobCtx := spotify.WithBackground(a.spotifyJobContext())
		if a.crawlWaitTurn(jobCtx, false) {
			if err := fn(jobCtx); err != nil && ctx.Err() == nil {
				if _, limited := spotify.IsRateLimited(err); !limited && !errors.Is(err, errWebAPIFallbackOff) && !errors.Is(err, spotify.ErrNoSession) {
					log.Printf("spotify: background refresh %s failed: %v", key, err)
				}
				// A limit or failure just drops the task; the entry is still
				// stale, so the next use queues it again.
			}
		}
		q.mu.Lock()
		delete(q.tasks, key)
		q.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
	}
}

// cachedSWR returns the cached value for providerType/providerID. Fresh:
// as is. Stale: the old value at once plus a background refresh. Missing:
// fetched now (the caller waits). fetch receives the context to use, so the
// background refresh runs at background priority.
func cachedSWR[T any](a *API, ctx context.Context, providerType, providerID string, ttl time.Duration, fetch func(context.Context) (T, error)) (T, error) {
	var zero T
	raw, found, stale, err := a.Store.GetSpotifyCache(providerType, providerID)
	if err == nil && found {
		var cached T
		if json.Unmarshal([]byte(raw), &cached) == nil {
			if stale {
				a.enqueueBackground(providerType+"/"+providerID, func(bg context.Context) error {
					fresh, err := fetch(bg)
					if err != nil {
						return err
					}
					if encoded, err := json.Marshal(fresh); err == nil {
						_ = a.Store.SetSpotifyCache(providerType, providerID, string(encoded), ttl)
					}
					return nil
				})
			}
			return cached, nil
		}
	}
	fresh, err := fetch(ctx)
	if err != nil {
		return zero, err
	}
	if encoded, err := json.Marshal(fresh); err == nil {
		_ = a.Store.SetSpotifyCache(providerType, providerID, string(encoded), ttl)
	}
	return fresh, nil
}
