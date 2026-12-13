package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

// playlistTrackListing retains provenance/completeness. An embed page can
// contain at most 100 entries, so that page cannot prove a playlist is
// complete. This shape is stored under the existing "playlist-tracks" key;
// historical []CatalogTrack blobs remain readable.
type playlistTrackListing struct {
	Tracks   []spotify.CatalogTrack `json:"tracks"`
	Complete bool                   `json:"complete"`
	Source   string                 `json:"source,omitempty"`
	// When the Web API denies a foreign playlist, don't hammer the endpoint
	// on every 20-minute cache expiry. Playback remains Spotify's job.
	IncompleteReason string `json:"incomplete_reason,omitempty"`
	SnapshotID       string `json:"snapshot_id,omitempty"`
	Legacy           bool   `json:"-"`
}

const (
	playlistPartialCacheTTL = 20 * time.Minute
	// Spotify's Development Mode rejects full foreign playlist listings.
	// A 403 is an access policy, not a transient error to retry repeatedly.
	playlistForbiddenCacheTTL = 6 * time.Hour
)

func decodePlaylistTrackListing(raw string) (playlistTrackListing, error) {
	var listing playlistTrackListing
	if strings.HasPrefix(strings.TrimSpace(raw), "[") {
		if err := json.Unmarshal([]byte(raw), &listing.Tracks); err != nil {
			return playlistTrackListing{}, err
		}
		// Legacy arrays did not remember which source supplied them.
		// A list of exactly 100 can be an embed cut; 500 could be a
		// Web API cap. Neither is safe to declare complete.
		count := len(listing.Tracks)
		listing.Complete = count > 0 && count != spotify.EmbedTrackListCap && count != 500
		listing.Source = "legacy"
		listing.Legacy = true
	} else if err := json.Unmarshal([]byte(raw), &listing); err != nil {
		return playlistTrackListing{}, err
	}
	if listing.Tracks == nil {
		return playlistTrackListing{}, fmt.Errorf("empty playlist track cache")
	}
	return listing, nil
}

func (a *API) loadPlaylistTrackListing(id string) (playlistTrackListing, bool, bool, error) {
	raw, found, stale, err := a.Store.GetSpotifyCache("playlist-tracks", id)
	if err != nil || !found {
		return playlistTrackListing{}, false, stale, err
	}
	listing, err := decodePlaylistTrackListing(raw)
	if err != nil {
		return playlistTrackListing{}, false, stale, err
	}
	return listing, true, stale, nil
}

func (a *API) storePlaylistTrackListing(id string, listing playlistTrackListing) error {
	if len(listing.Tracks) == 0 {
		return fmt.Errorf("refuse empty Spotify playlist list")
	}
	previous, found, _, err := a.loadPlaylistTrackListing(id)
	if err != nil {
		return err
	}
	// A temporary authorization/rate-limit issue must NEVER replace a
	// complete historical list by an embed fragment or capped API page.
	if found && previous.Complete && !listing.Complete {
		return nil
	}
	ttl := playlistTracksCacheTL
	if !listing.Complete {
		ttl = playlistPartialCacheTTL
		if listing.IncompleteReason == "spotify_restricted" {
			ttl = playlistForbiddenCacheTTL
		}
	}
	raw, err := json.Marshal(listing)
	if err != nil {
		return err
	}
	return a.Store.SetSpotifyCache("playlist-tracks", id, string(raw), ttl)
}

// playlistTrackListingCached applies stale-while-revalidate without
// permitting incomplete refreshes to overwrite known-complete data.
// Missing entries fetch once; stale entries return immediately and queue
// one background request, respecting the existing budget/429 controls.
// queuePlaylistCompletion runs only when a playlist is incomplete and either
// new or expired. The shared queue deduplicates refreshes across UI polls.
func (a *API) queuePlaylistCompletion(id string) {
	a.enqueueBackground("playlist-tracks/"+id, func(bg context.Context) error {
		prior, found, _, err := a.loadPlaylistTrackListing(id)
		if err != nil {
			return err
		}
		if found && prior.Complete && prior.Source == listFromWebAPI &&
			prior.SnapshotID != "" && a.SpotifyWebAPI != nil {
			snapshot, err := a.SpotifyWebAPI.GetPlaylistSnapshot(bg, id)
			if err != nil {
				return err
			} // keep previous complete list
			if snapshot == prior.SnapshotID {
				return a.storePlaylistTrackListing(id, prior) // just renew TTL
			}
		}
		fresh, err := a.fetchPlaylistTrackListing(bg, id)
		if err != nil {
			return err
		}
		return a.storePlaylistTrackListing(id, fresh)
	})
}

func (a *API) playlistTrackListingCached(ctx context.Context, id string) (playlistTrackListing, error) {
	cached, found, stale, err := a.loadPlaylistTrackListing(id)
	if err != nil {
		return playlistTrackListing{}, err
	}
	if found {
		if cached.Legacy && !cached.Complete {
			// Old installations have unlabelled 100/500-track arrays.
			// Convert once to the short-lived partial envelope and queue a
			// single completion instead of waiting up to two more hours.
			if err := a.storePlaylistTrackListing(id, cached); err != nil {
				return playlistTrackListing{}, err
			}
			a.queuePlaylistCompletion(id)
		} else if stale {
			a.queuePlaylistCompletion(id)
		}
		return cached, nil
	}
	fresh, err := a.fetchPlaylistTrackListing(ctx, id)
	if err != nil {
		return playlistTrackListing{}, err
	}
	if err := a.storePlaylistTrackListing(id, fresh); err != nil {
		return playlistTrackListing{}, err
	}
	if !fresh.Complete {
		a.queuePlaylistCompletion(id)
	}
	return fresh, nil
}
