package server

import (
	"context"
	"errors"
	"log"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// Warm-up when something is added.
//
// As soon as an artist, album, playlist or show is added, everything useful that
// can be loaded without the Web API is fetched in the background: an artist's
// albums (go-librespot's artist listing), an album's or playlist's track list
// (go-librespot, embed pages if enabled), and covers. Shows deliberately defer
// their potentially large episode list until the first open. If text-to-speech is
// active, the names are queued for speech at low priority. The Web API is
// never used here (withoutWebAPI); if a source is not available right now
// (no Connect session yet) nothing is lost, the data is fetched on first use.

const (
	// warmTrackTTSLimit bounds the track titles queued for speech per album or
	// playlist (Pi-sized: speech jobs are rendered one by one at low priority).
	warmTrackTTSLimit = 60
)

// warmAddedItem queues the warm-up of a just added item; one background task
// at a time, like every other Spotify background work.
func (a *API) warmAddedItem(item store.SpotifyContentItem) {
	if a.Store == nil {
		return
	}
	providerType, id := item.ProviderType, item.ProviderID
	a.enqueueBackground("warm/"+providerType+"/"+id, func(ctx context.Context) error {
		err := a.warmSpotifyContent(withoutWebAPI(ctx), providerType, id)
		if errors.Is(err, spotify.ErrNoSession) || errors.Is(err, errWebAPIFallbackOff) || errors.Is(err, errWarmNothing) {
			return nil // not available right now; fetched on first use
		}
		return err
	})
}

var errWarmNothing = errors.New("nothing to warm up from the available sources")

func (a *API) ttsEnsure(ctx context.Context, sourceType, ref, text string) {
	a.autoEnsureTTS(ctx, sourceType, ref, text, tts.PriorityLow)
}

func (a *API) warmSpotifyContent(ctx context.Context, providerType, id string) error {
	switch providerType {
	case "artist":
		c, ok := a.librespotArtistAlbums(ctx, id)
		if !ok {
			return errWarmNothing
		}
		limit := len(c.Albums)
		if limit > artistPrefetchLimit {
			limit = artistPrefetchLimit
		}
		for _, al := range c.Albums[:limit] {
			ref := al.AlbumID
			if ref == "" {
				ref = "ctx-" + al.Key
			}
			a.ttsEnsure(ctx, "spotify-browse-album", ref, al.Name)
			if a.ArtworkCache != nil && al.Cover != "" && (a.AllowInsecureArtworkURLs || validateArtworkCoverURL(al.Cover) == nil) {
				if _, err := a.ArtworkCache.Fetch(ctx, "spotify:album:"+ref, al.Cover); err != nil && ctx.Err() == nil {
					log.Printf("artwork: warm-up cover for album %s failed: %v", ref, err)
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		return nil
	case "album", "playlist":
		var tracks []spotify.CatalogTrack
		var err error
		ttl := albumTracksCacheTTL
		if providerType == "album" {
			tracks, err = a.fetchAlbumTracks(ctx, id)
		} else {
			tracks, err = a.fetchPlaylistTracks(ctx, id)
			ttl = playlistTracksCacheTL
		}
		if err != nil {
			return err
		}
		a.cacheMeta(providerType+"-tracks", id, tracks, ttl)
		for i, t := range tracks {
			if i >= warmTrackTTSLimit {
				break
			}
			a.ttsEnsure(ctx, "spotify-browse-track", t.ID, t.Name)
		}
		return nil
	case "show":
		// Show episode lists are available through the active go-librespot
		// session or the official Web API. Do not spend Web API quota merely
		// because an admin added a Show; first open will warm/cache it.
		return errWarmNothing
	}
	return nil
}
