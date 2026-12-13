package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

// Where catalog metadata comes from.
//
// Three modes (admin: Provider -> Anfrage-Limit -> Metadaten-Quelle):
//
//	auto  (default) name and cover of an added artist/album/playlist come from
//	      Spotify's official public oEmbed endpoint (no Web API quota). Shows use
//	      the official Web API because oEmbed can describe the latest episode
//	      instead of the Show. Album and playlist track lists come from
//	      go-librespot, else from the public embed pages
//	      (open.spotify.com/embed/...); artist album lists and remaining
//	      fallbacks use the Web API. The embed HTML is not a documented API and
//	      Spotify's developer terms restrict automated retrieval of Spotify
//	      content; the owner decided on 2026-10-21 to use it by default anyway,
//	      since Soloist boxes have no go-librespot and every list otherwise
//	      cost a Web API request.
//	embed like auto, and names/covers of albums and playlists also come from
//	      the embed page (one fetch answers name and track list).
//	api   the Web API only.
//
// Track lists of albums and playlists come first from go-librespot's
// GET /context/tracks (Spotify's internal API, the component that already
// plays the music; needs an active Connect session), in the modes auto and
// embed. An artist's album list always comes from the Web API (none of the
// other sources has it). Any failure of a source falls back to the next one.

const (
	sourceCacheType = "settings"
	sourceCacheID   = "spotify_metadata_source"
	sourceAuto      = "auto"
	sourceEmbed     = "embed"
	sourceAPI       = "api"

	// spotifyCacheMaxAge: Spotify's terms only allow temporary caching of
	// metadata. Catalog data (names, track lists, album crawls) not written
	// for this long is deleted (see startCacheRetention); used items are
	// refreshed long before that.
	spotifyCacheMaxAge = 30 * 24 * time.Hour
)

// metadataSource returns the configured source ("auto" by default).
func (a *API) metadataSource() string {
	if a.Store != nil {
		if raw, found, _, err := a.Store.GetSpotifyCache(sourceCacheType, sourceCacheID); err == nil && found {
			if v := strings.Trim(raw, "\""); v == sourceAPI || v == sourceAuto || v == sourceEmbed {
				return v
			}
		}
	}
	return sourceAuto
}

// useOEmbed: the official oEmbed endpoint may deliver names and covers.
func (a *API) useOEmbed() bool {
	return a.SpotifyEmbed != nil && a.metadataSource() != sourceAPI
}

// useEmbedPages: the (unofficial) embed pages may deliver track lists.
func (a *API) useEmbedPages() bool {
	return a.SpotifyEmbed != nil && a.metadataSource() != sourceAPI
}

// useEmbedForMeta: names and covers come from the embed page instead of the
// official oEmbed endpoint (mode embed only).
func (a *API) useEmbedForMeta() bool {
	return a.SpotifyEmbed != nil && a.metadataSource() == sourceEmbed
}

// oembedMeta returns name and images of a supported Spotify resource via oEmbed.
func (a *API) oembedMeta(ctx context.Context, kind spotify.ResourceType, id string) (name string, images []spotify.CatalogImage, err error) {
	info, err := a.SpotifyEmbed.OEmbed(ctx, kind, id)
	if err != nil {
		return "", nil, err
	}
	if info.ThumbnailURL != "" {
		images = []spotify.CatalogImage{{URL: info.ThumbnailURL, Width: info.ThumbnailWidth, Height: info.ThumbnailWidth}}
	}
	return info.Title, images, nil
}

// embedCancelled: the caller gave up (context ended); that is not a reason to
// start a Web API request as a fallback.
func embedCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (a *API) cacheMeta(providerType, id string, v any, ttl time.Duration) {
	if encoded, err := json.Marshal(v); err == nil {
		_ = a.Store.SetSpotifyCache(providerType, id, string(encoded), ttl)
	}
}

func (a *API) albumFromEmbed(ctx context.Context, id string) (spotify.CatalogAlbum, []spotify.CatalogTrack, error) {
	album, tracks, err := a.SpotifyEmbed.Album(ctx, id)
	if err != nil {
		return album, tracks, err
	}
	// One embed page answers both questions: keep both, so opening the album
	// later needs no further request.
	a.cacheMeta("meta:album", id, album, metadataCacheTTL)
	a.cacheMeta("album-tracks", id, tracks, albumTracksCacheTTL)
	return album, tracks, nil
}

func (a *API) playlistFromEmbed(ctx context.Context, id string) (spotify.CatalogPlaylist, []spotify.CatalogTrack, error) {
	pl, tracks, err := a.SpotifyEmbed.Playlist(ctx, id)
	if err != nil {
		return pl, tracks, err
	}
	a.cacheMeta("meta:playlist", id, pl, metadataCacheTTL)
	// Do not cache the tracks yet: Embed may be truncated at 100 items.
	return pl, tracks, nil
}

func (a *API) fetchArtistMeta(ctx context.Context, id string) (spotify.CatalogArtist, error) {
	if a.useOEmbed() {
		name, images, err := a.oembedMeta(ctx, spotify.ResourceArtist, id)
		if err == nil {
			return spotify.CatalogArtist{ID: id, Name: name, URI: "spotify:artist:" + id, Images: images}, nil
		}
		if embedCancelled(err) {
			return spotify.CatalogArtist{}, err
		}
	}
	if !webAPIAllowed(ctx) {
		return spotify.CatalogArtist{}, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return spotify.CatalogArtist{}, err
	}
	return a.SpotifyWebAPI.GetArtist(ctx, id)
}

func (a *API) fetchAlbumMeta(ctx context.Context, id string) (spotify.CatalogAlbum, error) {
	if a.useEmbedForMeta() {
		album, _, err := a.albumFromEmbed(ctx, id)
		if err == nil {
			return album, nil
		}
		if embedCancelled(err) {
			return album, err
		}
	}
	if a.useOEmbed() {
		name, images, err := a.oembedMeta(ctx, spotify.ResourceAlbum, id)
		if err == nil {
			return spotify.CatalogAlbum{ID: id, Name: name, URI: "spotify:album:" + id, Images: images}, nil
		}
		if embedCancelled(err) {
			return spotify.CatalogAlbum{}, err
		}
	}
	if !webAPIAllowed(ctx) {
		return spotify.CatalogAlbum{}, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return spotify.CatalogAlbum{}, err
	}
	return a.SpotifyWebAPI.GetAlbum(ctx, id)
}

func (a *API) fetchPlaylistMeta(ctx context.Context, id string) (spotify.CatalogPlaylist, error) {
	if a.useEmbedForMeta() {
		pl, _, err := a.playlistFromEmbed(ctx, id)
		if err == nil {
			return pl, nil
		}
		if embedCancelled(err) {
			return pl, err
		}
	}
	if a.useOEmbed() {
		name, images, err := a.oembedMeta(ctx, spotify.ResourcePlaylist, id)
		if err == nil {
			return spotify.CatalogPlaylist{ID: id, Name: name, URI: "spotify:playlist:" + id, Images: images}, nil
		}
		if embedCancelled(err) {
			return spotify.CatalogPlaylist{}, err
		}
	}
	if !webAPIAllowed(ctx) {
		return spotify.CatalogPlaylist{}, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return spotify.CatalogPlaylist{}, err
	}
	return a.SpotifyWebAPI.GetPlaylist(ctx, id)
}

func (a *API) fetchShowMeta(ctx context.Context, id string) (spotify.CatalogShow, error) {
	// Do not use Spotify oEmbed for Shows. In current production responses a
	// Show URL/URI can resolve to the latest episode's title/artwork instead of
	// the Show itself, which would persist the wrong medium identity. The
	// official Show endpoint is the authoritative source here.
	if !webAPIAllowed(ctx) {
		return spotify.CatalogShow{}, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return spotify.CatalogShow{}, err
	}
	return a.SpotifyWebAPI.GetShow(ctx, id)
}

// librespotWait bounds how long a tap waits for go-librespot's background
// enumeration before the next source is tried; warm-up work may wait longer.
var (
	librespotTapWait        = 6 * time.Second
	librespotBackgroundWait = 45 * time.Second
	librespotPoll           = 600 * time.Millisecond
)

// librespotTracks lists a context's tracks through go-librespot. It reports
// ok=false when that source is not usable right now (mode api, no client,
// Soloist backend, no Connect session, listing not ready in time).
func (a *API) librespotTracks(ctx context.Context, uri string) (tracks []spotify.CatalogTrack, ok bool) {
	if a.Spotify == nil || a.metadataSource() == sourceAPI {
		return nil, false
	}
	lister, isLister := a.Spotify.Client().(spotify.ContextLister)
	if !isLister {
		return nil, false
	}
	wait := librespotTapWait
	if spotify.IsBackgroundContext(ctx) {
		wait = librespotBackgroundWait
	}
	tracks, _, err := spotify.WaitContextTracks(ctx, lister, uri, wait, librespotPoll)
	if err != nil {
		if !errors.Is(err, spotify.ErrNoSession) && !embedCancelled(err) {
			log.Printf("spotify: go-librespot could not list %s, using the next source: %v", uri, err)
		}
		return nil, false
	}
	return tracks, true
}

func (a *API) librespotEpisodes(ctx context.Context, uri string) (episodes []spotify.CatalogEpisode, ok bool) {
	if a.Spotify == nil || a.metadataSource() == sourceAPI {
		return nil, false
	}
	lister, isLister := a.Spotify.Client().(spotify.ContextLister)
	if !isLister {
		return nil, false
	}
	wait := librespotTapWait
	if spotify.IsBackgroundContext(ctx) {
		wait = librespotBackgroundWait
	}
	episodes, err := spotify.WaitContextEpisodes(ctx, lister, uri, wait, librespotPoll)
	if err != nil {
		if !errors.Is(err, spotify.ErrNoSession) && !embedCancelled(err) {
			log.Printf("spotify: go-librespot could not list %s, using the Web API fallback: %v", uri, err)
		}
		return nil, false
	}
	return episodes, true
}

// Where a track list came from (the preload counts them separately).
const (
	listFromLibrespot = "librespot"
	listFromEmbed     = "embed"
	listFromWebAPI    = "webapi"
)

func (a *API) fetchAlbumTracks(ctx context.Context, id string) ([]spotify.CatalogTrack, error) {
	tracks, _, err := a.fetchAlbumTracksFrom(ctx, id)
	return tracks, err
}

func (a *API) fetchAlbumTracksFrom(ctx context.Context, id string) ([]spotify.CatalogTrack, string, error) {
	if tracks, ok := a.librespotTracks(ctx, "spotify:album:"+id); ok {
		return tracks, listFromLibrespot, nil
	}
	// A long embed list may be cut at EmbedTrackListCap; it is kept (and then
	// cached like any list until its TTL) only when the Web API cannot answer.
	var cut []spotify.CatalogTrack
	if a.useEmbedPages() {
		_, tracks, err := a.albumFromEmbed(ctx, id)
		if err == nil {
			return tracks, listFromEmbed, nil
		}
		if embedCancelled(err) {
			return nil, "", err
		}
		if errors.Is(err, spotify.ErrEmbedTruncated) {
			cut = tracks
		}
	}
	tracks, err := a.webAPIAlbumTracks(ctx, id)
	if err != nil && cut != nil && !embedCancelled(err) {
		return cut, listFromEmbed, nil
	}
	return tracks, listFromWebAPI, err
}

func (a *API) webAPIAlbumTracks(ctx context.Context, id string) ([]spotify.CatalogTrack, error) {
	if !webAPIAllowed(ctx) {
		return nil, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return nil, err
	}
	return a.SpotifyWebAPI.GetAlbumTracks(ctx, id)
}

func (a *API) fetchPlaylistTracks(ctx context.Context, id string) ([]spotify.CatalogTrack, error) {
	listing, err := a.fetchPlaylistTrackListing(ctx, id)
	return listing.Tracks, err
}

func (a *API) fetchPlaylistTracksFrom(ctx context.Context, id string) ([]spotify.CatalogTrack, string, error) {
	listing, err := a.fetchPlaylistTrackListing(ctx, id)
	return listing.Tracks, listing.Source, err
}

func (a *API) fetchPlaylistTrackListing(ctx context.Context, id string) (playlistTrackListing, error) {
	if tracks, ok := a.librespotTracks(ctx, "spotify:playlist:"+id); ok {
		return playlistTrackListing{Tracks: tracks, Complete: true, Source: listFromLibrespot}, nil
	}
	var partial []spotify.CatalogTrack
	if a.useEmbedPages() {
		_, tracks, err := a.playlistFromEmbed(ctx, id)
		if err == nil && len(tracks) > 0 {
			return playlistTrackListing{Tracks: tracks, Complete: true, Source: listFromEmbed}, nil
		}
		if embedCancelled(err) {
			return playlistTrackListing{}, err
		}
		if errors.Is(err, spotify.ErrEmbedTruncated) {
			partial = tracks
		}
	}
	// On a touch, never spend 7-20 API calls while a user waits for
	// a large playlist. Show the first 100 as partial immediately; the
	// background completion uses the existing paced, quota-aware client.
	if len(partial) > 0 && !spotify.IsBackgroundContext(ctx) {
		return playlistTrackListing{Tracks: partial, Complete: false, Source: listFromEmbed}, nil
	}
	// Spotify may reject editorial playlists with HTTP 403.
	// Retain the Embed fragment, but NEVER claim it is complete.
	if !webAPIAllowed(ctx) {
		if len(partial) > 0 {
			return playlistTrackListing{Tracks: partial, Complete: false, Source: listFromEmbed}, nil
		}
		return playlistTrackListing{}, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		if len(partial) > 0 {
			return playlistTrackListing{Tracks: partial, Complete: false, Source: listFromEmbed}, nil
		}
		return playlistTrackListing{}, err
	}
	// Even with no Embed result (API-only mode), return a short preview
	// promptly and complete the list through the background queue.
	if !spotify.IsBackgroundContext(ctx) {
		ctx = spotify.WithPlaylistPreview(ctx)
	}
	tracks, complete, err := a.SpotifyWebAPI.GetPlaylistTracksDetailed(ctx, id)
	if err == nil && len(tracks) > 0 {
		result := playlistTrackListing{Tracks: tracks, Complete: complete, Source: listFromWebAPI}
		// Best-effort revision: never fail an otherwise complete list just
		// because Spotify won't grant the optional snapshot endpoint.
		if complete && spotify.IsBackgroundContext(ctx) {
			if snapshot, snapshotErr := a.SpotifyWebAPI.GetPlaylistSnapshot(ctx, id); snapshotErr == nil {
				result.SnapshotID = snapshot
			}
		}
		return result, nil
	}
	if len(partial) > 0 && !embedCancelled(err) {
		listing := playlistTrackListing{Tracks: partial, Complete: false, Source: listFromEmbed}
		if spotify.IsPlaylistAccessForbidden(err) {
			listing.IncompleteReason = "spotify_restricted"
		}
		return listing, nil
	}
	if err != nil {
		return playlistTrackListing{}, err
	}
	return playlistTrackListing{}, errors.New("Spotify playlist returned no tracks")
}

func (a *API) webAPIPlaylistTracks(ctx context.Context, id string) ([]spotify.CatalogTrack, error) {
	if !webAPIAllowed(ctx) {
		return nil, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return nil, err
	}
	return a.SpotifyWebAPI.GetPlaylistTracks(ctx, id)
}

// spotifyReadyFor is the precheck of the touch routes (children). Albums and
// playlists may be satisfied by embed pages; Shows may be satisfied by the
// active go-librespot context lister. Artist album lists otherwise require the
// Web API, and Show browsing falls back to it when the local context is absent.
func (a *API) spotifyReadyFor(resourceType spotify.ResourceType) error {
	if (resourceType == spotify.ResourceAlbum || resourceType == spotify.ResourcePlaylist) && a.useEmbedPages() {
		return nil
	}
	if resourceType == spotify.ResourceShow && a.Spotify != nil && a.metadataSource() != sourceAPI {
		if _, ok := a.Spotify.Client().(spotify.ContextLister); ok {
			return nil
		}
	}
	return a.spotifyReady()
}

// spotifyResolveReadyFor is the precheck of "add by link". Artists, albums
// and playlists can use oEmbed without the Web API. Shows intentionally use
// the authoritative Web API metadata endpoint; Spotify oEmbed may describe the
// latest episode instead of the Show itself.
func (a *API) spotifyResolveReadyFor(resourceType spotify.ResourceType) error {
	if resourceType != spotify.ResourceShow && a.useOEmbed() {
		return nil
	}
	return a.spotifyReady()
}

// startCacheRetention deletes cached catalog data older than
// spotifyCacheMaxAge at start and then daily.
func (a *API) startCacheRetention() {
	if a.Store == nil {
		return
	}
	a.runBackground(func(ctx context.Context) {
		for {
			if n, err := a.Store.PurgeSpotifyCache(spotifyCacheMaxAge, limitsCacheType, sourceCacheType); err != nil {
				log.Printf("spotify: cache retention failed: %v", err)
			} else if n > 0 {
				log.Printf("spotify: removed %d cached catalog entries older than %s", n, spotifyCacheMaxAge)
			}
			if !sleepCtx(ctx, 24*time.Hour) {
				return
			}
		}
	})
}

// ---- admin: source switch and embed status

type spotifyEmbedView struct {
	Source       string `json:"source"`
	Available    bool   `json:"available"`
	RequestsHour int    `json:"requests_hour"`
	BlockedUntil string `json:"blocked_until,omitempty"`
	LastError    string `json:"last_error,omitempty"`
}

func (a *API) spotifyEmbedView() spotifyEmbedView {
	v := spotifyEmbedView{Source: a.metadataSource(), Available: a.SpotifyEmbed != nil}
	if a.SpotifyEmbed != nil {
		st := a.SpotifyEmbed.Stats()
		v.RequestsHour, v.LastError = st.RequestsHour, st.LastError
		if !st.BlockedUntil.IsZero() {
			v.BlockedUntil = st.BlockedUntil.UTC().Format(time.RFC3339)
		}
	}
	return v
}

func (a *API) registerSpotifySourceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/admin/spotify/metadata-source", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			Source string `json:"source"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Source != sourceAuto && input.Source != sourceEmbed && input.Source != sourceAPI {
			problem(w, http.StatusBadRequest, errors.New("source must be auto, embed or api"))
			return
		}
		if err := a.Store.SetSpotifyCache(sourceCacheType, sourceCacheID, `"`+input.Source+`"`, crawlStateTTL); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.spotifyEmbedView())
	})
}
