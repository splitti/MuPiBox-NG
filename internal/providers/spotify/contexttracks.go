package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Track lists through go-librespot.
//
// go-librespot (the Spotify Connect daemon that already plays the music)
// offers GET /context/tracks?uri=... : the tracks of an album, playlist
// (including Spotify's own), artist or show with name, artists, cover and
// duration, "fetched via the internal API (not the rate-limited public Web
// API)". It needs an active Connect session (the box was selected once in the
// Spotify app) and metadata.enabled in go-librespot's config (WriteConfig sets
// it). The listing is enumerated in the background: the endpoint answers with
// what is known and the caller polls until ready and cached == length.

// ErrNoSession: no active Connect session (go-librespot answers 204).
var ErrNoSession = errors.New("go-librespot: no active spotify session")

// ErrContextTracksUnavailable: this go-librespot cannot list contexts
// (metadata disabled, or an old version).
var ErrContextTracksUnavailable = errors.New("go-librespot: context track listing unavailable")

// ContextTrack is one listed track's metadata.
type ContextTrack struct {
	Name          string   `json:"name"`
	ArtistNames   []string `json:"artist_names"`
	AlbumName     string   `json:"album_name"`
	AlbumCoverURL *string  `json:"album_cover_url"`
	// AlbumURI is only present in go-librespot versions that expose it (a
	// proposal upstream); older ones leave it empty and the album identity is
	// derived from name, release date and cover.
	AlbumURI    string `json:"album_uri"`
	ReleaseDate string `json:"release_date"`
	Duration    int64  `json:"duration"`
	TrackNumber int    `json:"track_number"`
	DiscNumber  int    `json:"disc_number"`
}

// ContextTrackItem is one entry; Track is nil until its metadata is cached.
type ContextTrackItem struct {
	URI   string        `json:"uri"`
	Track *ContextTrack `json:"track"`
}

// ContextTracks is go-librespot's listing of a context.
type ContextTracks struct {
	URI    string             `json:"uri"`
	Ready  bool               `json:"ready"`
	Length int                `json:"length"`
	Cached int                `json:"cached"`
	Tracks []ContextTrackItem `json:"tracks"`
}

// ContextLister is implemented by playback clients that can list contexts
// (go-librespot; not Soloist).
type ContextLister interface {
	ContextTracks(ctx context.Context, uri string) (ContextTracks, error)
}

// ContextTracks calls GET /context/tracks.
func (c *Client) ContextTracks(ctx context.Context, uri string) (ContextTracks, error) {
	data, code, err := c.do(ctx, http.MethodGet, "/context/tracks?uri="+url.QueryEscape(uri), nil)
	switch {
	case code == http.StatusNoContent:
		return ContextTracks{}, ErrNoSession
	case code == http.StatusNotFound:
		return ContextTracks{}, ErrContextTracksUnavailable
	case err != nil:
		return ContextTracks{}, err
	}
	var out ContextTracks
	if err := json.Unmarshal(data, &out); err != nil {
		return ContextTracks{}, err
	}
	return out, nil
}

// WaitContextTracks polls the listing until it is complete (ready and every
// entry has metadata) and returns it as catalog tracks (only spotify:track:
// entries; episodes and blanks are skipped). It gives up after timeout with
// an error so the caller can use another source.
func WaitContextTracks(ctx context.Context, l ContextLister, uri string, timeout, poll time.Duration) ([]CatalogTrack, string, error) {
	list, err := WaitContextListing(ctx, l, uri, timeout, poll)
	if err != nil {
		return nil, "", err
	}
	tracks, cover := list.catalogTracks()
	if len(tracks) == 0 {
		return nil, "", errors.New("go-librespot: listing has no playable tracks")
	}
	return tracks, cover, nil
}

// WaitContextEpisodes mirrors WaitContextTracks for Spotify podcast shows.
// go-librespot exposes show contexts through the same context/tracks endpoint,
// but their entries use spotify:episode: URIs.
func WaitContextEpisodes(ctx context.Context, l ContextLister, uri string, timeout, poll time.Duration) ([]CatalogEpisode, error) {
	list, err := WaitContextListing(ctx, l, uri, timeout, poll)
	if err != nil {
		return nil, err
	}
	episodes := list.catalogEpisodes()
	if len(episodes) == 0 {
		return nil, errors.New("go-librespot: listing has no playable episodes")
	}
	return episodes, nil
}

// WaitContextListing polls until the listing is complete (ready and every
// entry has metadata) and returns it unchanged.
func WaitContextListing(ctx context.Context, l ContextLister, uri string, timeout, poll time.Duration) (ContextTracks, error) {
	deadline := time.Now().Add(timeout)
	for {
		list, err := l.ContextTracks(ctx, uri)
		if err != nil {
			return ContextTracks{}, err
		}
		if list.Ready && list.Length > 0 && list.Cached >= list.Length {
			return list, nil
		}
		if list.Ready && list.Length == 0 {
			return ContextTracks{}, errors.New("go-librespot: listing is empty")
		}
		if time.Now().Add(poll).After(deadline) {
			return ContextTracks{}, errors.New("go-librespot: listing not ready in time")
		}
		select {
		case <-time.After(poll):
		case <-ctx.Done():
			return ContextTracks{}, ctx.Err()
		}
	}
}

func (l ContextTracks) catalogEpisodes() []CatalogEpisode {
	const prefix = "spotify:episode:"
	out := make([]CatalogEpisode, 0, len(l.Tracks))
	for _, item := range l.Tracks {
		if item.Track == nil || !strings.HasPrefix(item.URI, prefix) || item.Track.Name == "" {
			continue
		}
		episode := CatalogEpisode{
			ID: strings.TrimPrefix(item.URI, prefix), Name: item.Track.Name, URI: item.URI,
			DurationMS: item.Track.Duration, ReleaseDate: item.Track.ReleaseDate,
		}
		if item.Track.AlbumCoverURL != nil && strings.TrimSpace(*item.Track.AlbumCoverURL) != "" {
			episode.Images = []CatalogImage{{URL: strings.TrimSpace(*item.Track.AlbumCoverURL)}}
		}
		out = append(out, episode)
	}
	return out
}

func (l ContextTracks) catalogTracks() (tracks []CatalogTrack, cover string) {
	const prefix = "spotify:track:"
	n := 0
	for _, item := range l.Tracks {
		if item.Track == nil || !strings.HasPrefix(item.URI, prefix) || item.Track.Name == "" {
			continue
		}
		n++
		t := item.Track
		ct := CatalogTrack{ID: strings.TrimPrefix(item.URI, prefix), Name: t.Name, URI: item.URI, DurationMS: t.Duration,
			TrackNumber: t.TrackNumber, DiscNumber: t.DiscNumber}
		if ct.TrackNumber == 0 {
			ct.TrackNumber = n
		}
		if ct.DiscNumber == 0 {
			ct.DiscNumber = 1
		}
		for _, name := range t.ArtistNames {
			ct.Artists = append(ct.Artists, CatalogArtist{Name: name})
		}
		tracks = append(tracks, ct)
		if cover == "" && t.AlbumCoverURL != nil {
			cover = *t.AlbumCoverURL
		}
	}
	return tracks, cover
}
