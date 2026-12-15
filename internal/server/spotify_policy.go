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
	if a.Connectivity == nil {
		return
	}
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	if err := a.syncSpotifyServices(a.spotifyUseAllowed()); err != nil {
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
