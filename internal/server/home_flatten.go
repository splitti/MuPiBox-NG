package server

import (
	"context"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

const (
	phase44FlattenProbeCacheType = "phase44-flatten-probe"
	phase44FlattenProbeTTL       = 10 * time.Minute
)

// scheduleFlattenArtistRefresh is deliberately throttled independently of the
// normal crawl queue. Home is polled every two seconds; a provider outage must
// not turn a missing flatten cache into one failed crawl attempt every poll.
func (a *API) scheduleFlattenArtistRefresh(artistID string) {
	if a.Store == nil || artistID == "" {
		return
	}
	if _, found, stale, err := a.Store.GetSpotifyCache(phase44FlattenProbeCacheType, artistID); err == nil && found && !stale {
		return
	}
	_ = a.Store.SetSpotifyCache(phase44FlattenProbeCacheType, artistID, "1", phase44FlattenProbeTTL)
	// Try only the local go-librespot source. The Home screen is polled every
	// two seconds and must NEVER schedule a Web API artist crawl: a single
	// flattened category could otherwise exhaust the shared Spotify quota.
	a.enqueueBackground("phase44/warm/"+artistID, func(ctx context.Context) error {
		_, _ = a.librespotArtistAlbums(withoutWebAPI(ctx), artistID)
		return nil
	})
}

// flattenHomeChildren implements Phase 44 without adding network latency to
// /api/home. QML polls Home every two seconds, so this function only consumes
// already-persisted/in-memory provider caches. A cache miss returns ok=false
// and leaves the existing parent card in place.
func (a *API) flattenHomeChildren(parent HomeItem) ([]HomeItem, bool) {
	if !parent.Capabilities.CanBrowse {
		return nil, false
	}
	if parent.Provider != "spotify" || parent.SpotifyBrowse == nil || parent.SpotifyBrowse.ProviderType != "artist" {
		return nil, false
	}
	artistID := strings.TrimSpace(parent.SpotifyBrowse.ProviderID)
	if artistID == "" || a.Store == nil {
		return nil, false
	}
	filterKeys, _ := a.Store.HiddenSpotifyArtistAlbums(artistID)
	onlySelected := artistAllowlistEnabled(filterKeys)

	// Prefer the no-Web-API artist context cache when available. It is warmed
	// when the artist is added/opened and survives restarts. Some older
	// go-librespot versions do not expose album IDs; those children carry the
	// existing lazy album-target resolver instead of forcing a network lookup
	// during Home rendering.
	if ctxAlbums, ok := a.loadCtxAlbums(artistID); ok && len(ctxAlbums.Albums) > 0 {
		if !onlySelected && (ctxAlbums.FetchedAt.IsZero() || time.Since(ctxAlbums.FetchedAt) >= ctxAlbumsRefresh) {
			a.scheduleFlattenArtistRefresh(artistID)
		}
		return a.spotifyChildrenAsHome(artistID, a.ctxAlbumChildren(artistID, ctxAlbums)), true
	}

	// Otherwise use the persisted Web-API crawl state. Never call
	// artistFirstChunk/spotifyChildren here: both may wait on the network.
	if crawl, ok := a.loadCrawl(artistID); ok && len(crawl.Albums) > 0 {
		children := make([]spotifyChild, 0, len(crawl.Albums))
		hidden := a.artistExcludedKeys(artistID)
		for _, album := range crawl.Albums {
			if hidden[album.ID] {
				continue
			}
			year := album.ReleaseDate
			if len(year) >= 4 {
				year = year[:4]
			}
			children = append(children, spotifyChild{
				ProviderType:     "album",
				ProviderID:       album.ID,
				ProviderURI:      album.URI,
				Name:             album.Name,
				Subtitle:         strings.TrimSpace(year + " · " + album.AlbumType),
				Cover:            a.albumCoverURL(album.ID, spotify.PreferredImage(album.Images, 300)),
				Capabilities:     CapabilitiesForKind("spotify-album"),
				SpeechSourceType: "spotify-browse-album",
				SpeechSourceRef:  album.ID,
			})
		}
		if !onlySelected && (!crawl.Complete || crawl.refreshDue(a.crawlTuning().refreshEvery())) {
			a.scheduleFlattenArtistRefresh(artistID)
		}
		return a.spotifyChildrenAsHome(artistID, children), true
	}

	// Provider caches may be filled in the background; until then the normal
	// artist card remains visible. Scheduling is additionally throttled so a
	// provider outage cannot turn the 2-second Home poll into a retry storm.
	if !onlySelected {
		a.scheduleFlattenArtistRefresh(artistID)
	}
	return nil, false
}

func (a *API) spotifyChildrenAsHome(artistID string, children []spotifyChild) []HomeItem {
	out := make([]HomeItem, 0, len(children))
	for _, child := range children {
		if child.ProviderType != "album" || strings.TrimSpace(child.Name) == "" {
			continue
		}
		id := strings.TrimSpace(child.ProviderID)
		if id == "" {
			id = "ctx-" + child.ResolveKey
		}
		if id == "" {
			continue
		}
		item := HomeItem{
			ID:       "flatten-" + artistID + "-" + id,
			Kind:     "spotify-album",
			Title:    child.Name,
			Subtitle: child.Subtitle,
			// For albums derived from an artist, the date is Spotify's
			// release date, not the date the parent was added to MuPiBox.
			CreatedAt:        child.ReleaseDate,
			Cover:            child.Cover,
			Provider:         "spotify",
			OfflineAvailable: false,
			Capabilities:     CapabilitiesForKind("spotify-album"),
			SpeechSourceType: child.SpeechSourceType,
			SpeechSourceRef:  child.SpeechSourceRef,
		}
		if child.ResolveKey != "" {
			item.SpotifyAlbumResolve = &SpotifyAlbumResolveTarget{ArtistID: artistID, Key: child.ResolveKey}
		} else {
			uri := strings.TrimSpace(child.ProviderURI)
			if uri == "" && child.ProviderID != "" {
				uri = "spotify:album:" + child.ProviderID
			}
			if uri == "" {
				continue
			}
			item.SpotifyPlayURI = uri
		}
		normalizeHomeItemTargets(&item)
		out = append(out, item)
	}
	return out
}
