package server

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
)

func (a *API) syncSpotifyServices(enabled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	err := a.Connectivity.SetSpotifyServices(ctx, enabled)
	a.spotifyServiceSyncPending = err != nil
	return err
}

// AlignSpotifyServices also applies the policy to a Connect service left
// running by a prior release during an update.
func (a *API) AlignSpotifyServices() {
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	allowed := a.spotifyUseAllowed()
	a.syncSpotifyRuntime(allowed)
	if a.Connectivity == nil {
		return
	}
	if err := a.syncSpotifyServices(allowed); err != nil {
		log.Printf("spotify: could not align playback services: %v", err)
	}
}

// API instances with a Spotify runtime supplied by the appliance are wired to
// its persisted settings. API fixtures may supply in-memory playback clients.
func (a *API) spotifyUseAllowed() bool {
	return a.SpotifyAllowed == nil || a.SpotifyAllowed()
}

func spotifyRequiresPermission(r *http.Request) bool {
	path := r.URL.Path
	switch path {
	case "/api/spotify/status":
		return false // keep playback polling valid while the provider is off
	case "/api/library/spotify/search",
		"/api/admin/spotify/search",
		"/api/admin/spotify/resolve",
		"/api/admin/spotify/auth/start",
		"/api/admin/spotify/auth/complete",
		"/api/admin/spotify/soloist-update",
		"/api/admin/spotify/smart-sync/run":
		return true
	case "/api/admin/spotify/preload", "/api/admin/spotify/content":
		return r.Method == http.MethodPost
	}
	return strings.HasPrefix(path, "/api/spotify/") ||
		(strings.HasPrefix(path, "/api/admin/spotify/content/") && r.Method == http.MethodPost)
}

// The session context is cancelled on revocation, not merely on shutdown.
// No playback polling or scheduled catalog work runs before consent.
func (a *API) syncSpotifyRuntime(enabled bool) {
	a.spotifyRuntimeMu.Lock()
	if enabled == (a.spotifyRuntimeCancel != nil) {
		a.spotifyRuntimeMu.Unlock()
		return
	}
	if !enabled {
		a.spotifyRuntimeCancel()
		a.spotifyRuntimeCancel = nil
		a.spotifyRuntimeCtx = nil
		a.spotifyRuntimeMu.Unlock()
		a.CancelSpotifyPreload()
		return
	}
	ctx, cancel := context.WithCancel(a.backgroundContext())
	a.spotifyRuntimeCtx, a.spotifyRuntimeCancel = ctx, cancel
	a.spotifyRuntimeMu.Unlock()
	if a.Spotify != nil {
		a.runBackground(func(_ context.Context) {
			// A rapid disable/re-enable must not start two managers.
			a.spotifyManagerMu.Lock()
			defer a.spotifyManagerMu.Unlock()
			if ctx.Err() == nil {
				a.Spotify.Run(ctx)
			}
		})
	}
	a.ResumeSpotifyCrawls()
	a.StartSpotifySmartSync()
}

// spotifyJobContext also keeps standalone server test fixtures working.
func (a *API) SpotifyRequestContext() context.Context {
	return a.spotifyJobContext()
}

func (a *API) spotifyJobContext() context.Context {
	if a.SpotifyAllowed == nil {
		return a.backgroundContext()
	}
	a.spotifyRuntimeMu.Lock()
	defer a.spotifyRuntimeMu.Unlock()
	if a.spotifyRuntimeCtx != nil && a.spotifyUseAllowed() {
		return a.spotifyRuntimeCtx
	}
	ctx, cancel := context.WithCancel(a.backgroundContext())
	cancel()
	return ctx
}
