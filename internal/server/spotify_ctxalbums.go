package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

// An artist's albums without the Web API (transitional).
//
// go-librespot lists an artist context (GET /context/tracks?uri=spotify:artist:…)
// as the artist's tracks with album name, release date and cover but -- for
// now -- without the album URI (proposed upstream as `album_uri`). Grouping
// those tracks by album gives the album list with zero Web API requests. The
// album ID, needed to play a whole album, is only looked up when somebody
// taps it (one GET /tracks/{id}, remembered), and if that is not possible
// (limit, quota) the artist context is played from the album's first track.
// As soon as go-librespot reports album_uri, the albums arrive with real IDs.

const (
	ctxAlbumsCacheType = "artist-ctx-albums"
	ctxAlbumsRefresh   = 14 * 24 * time.Hour
)

type ctxAlbum struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Cover       string `json:"cover,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	TrackCount  int    `json:"track_count"`
	FirstTrack  string `json:"first_track"` // spotify:track:…
	AlbumID     string `json:"album_id,omitempty"`
}

type ctxAlbums struct {
	Albums    []ctxAlbum `json:"albums"`
	FetchedAt time.Time  `json:"fetched_at"`
	// Truncated: the artist context hit go-librespot's max_tracks, so albums
	// beyond that are missing from the list.
	Truncated bool `json:"truncated,omitempty"`
}

func ctxAlbumKey(t spotify.ContextTrack) string {
	if id := strings.TrimPrefix(t.AlbumURI, "spotify:album:"); id != "" && id != t.AlbumURI {
		return id
	}
	cover := ""
	if t.AlbumCoverURL != nil {
		cover = *t.AlbumCoverURL
	}
	sum := sha1.Sum([]byte(t.AlbumName + "|" + t.ReleaseDate + "|" + cover))
	return hex.EncodeToString(sum[:6])
}

// groupAlbums groups an artist listing's tracks into albums, in the order the
// albums first appear.
func groupAlbums(list spotify.ContextTracks) []ctxAlbum {
	var out []ctxAlbum
	index := map[string]int{}
	for _, item := range list.Tracks {
		if item.Track == nil || !strings.HasPrefix(item.URI, "spotify:track:") || item.Track.AlbumName == "" {
			continue
		}
		key := ctxAlbumKey(*item.Track)
		i, seen := index[key]
		if !seen {
			al := ctxAlbum{Key: key, Name: item.Track.AlbumName, ReleaseDate: item.Track.ReleaseDate, FirstTrack: item.URI}
			if item.Track.AlbumCoverURL != nil {
				al.Cover = *item.Track.AlbumCoverURL
			}
			if id := strings.TrimPrefix(item.Track.AlbumURI, "spotify:album:"); id != "" && id != item.Track.AlbumURI {
				al.AlbumID = id
			}
			index[key] = len(out)
			out = append(out, al)
			i = index[key]
		}
		out[i].TrackCount++
	}
	return out
}

func (a *API) loadCtxAlbums(artistID string) (ctxAlbums, bool) {
	raw, found, _, err := a.Store.GetSpotifyCache(ctxAlbumsCacheType, artistID)
	if err != nil || !found {
		return ctxAlbums{}, false
	}
	var c ctxAlbums
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ctxAlbums{}, false
	}
	return c, true
}

func (a *API) saveCtxAlbums(artistID string, c ctxAlbums) {
	if encoded, err := json.Marshal(c); err == nil {
		_ = a.Store.SetSpotifyCache(ctxAlbumsCacheType, artistID, string(encoded), crawlStateTTL)
	}
}

// librespotArtistAlbums returns the artist's albums from go-librespot,
// derived from the artist context. Cached (14 days, kept beyond that until it
// can be refreshed); ok=false when that source is not usable.
func (a *API) librespotArtistAlbums(ctx context.Context, artistID string) (ctxAlbums, bool) {
	if a.Spotify == nil || a.metadataSource() == sourceAPI {
		return ctxAlbums{}, false
	}
	cached, have := a.loadCtxAlbums(artistID)
	if have && time.Since(cached.FetchedAt) < ctxAlbumsRefresh {
		return cached, true
	}
	lister, isLister := a.Spotify.Client().(spotify.ContextLister)
	if !isLister {
		return cached, have
	}
	wait := librespotTapWait
	if spotify.IsBackgroundContext(ctx) {
		wait = librespotBackgroundWait
	}
	list, err := spotify.WaitContextListing(ctx, lister, "spotify:artist:"+artistID, wait, librespotPoll)
	if err != nil {
		return cached, have // stale beats nothing
	}
	fresh := ctxAlbums{Albums: groupAlbums(list), FetchedAt: time.Now(), Truncated: list.Length >= a.librespotMaxTracks()}
	if len(fresh.Albums) == 0 {
		return cached, have
	}
	// keep album IDs learned earlier
	known := map[string]string{}
	for _, al := range cached.Albums {
		if al.AlbumID != "" {
			known[al.Key] = al.AlbumID
		}
	}
	for i := range fresh.Albums {
		if fresh.Albums[i].AlbumID == "" {
			fresh.Albums[i].AlbumID = known[fresh.Albums[i].Key]
		}
	}
	a.saveCtxAlbums(artistID, fresh)
	return fresh, true
}

// librespotMaxTracks mirrors metadata.max_tracks written by WriteConfig.
func (a *API) librespotMaxTracks() int { return 2500 }

// ctxAlbumChildren renders the derived albums as browse children.
func (a *API) ctxAlbumChildren(artistID string, c ctxAlbums) []spotifyChild {
	items := make([]spotifyChild, 0, len(c.Albums))
	hidden := a.artistExcludedKeys(artistID)
	for _, al := range c.Albums {
		if hidden[al.AlbumID] || hidden["ctx-"+al.Key] {
			continue
		}
		coverRef := al.AlbumID
		if coverRef == "" {
			coverRef = "ctx-" + al.Key
		}
		// a warmed-up (cached) cover is preferred over Spotify's CDN URL
		child := spotifyChild{ProviderType: "album", Name: al.Name, Cover: a.albumCoverURL(coverRef, al.Cover), ReleaseDate: al.ReleaseDate, Capabilities: CapabilitiesForKind("spotify-album")}
		child.Subtitle = strings.TrimSpace(releaseYear(al.ReleaseDate) + " · " + trackCountLabel(a.boxLanguage(), al.TrackCount))
		child.Subtitle = strings.TrimPrefix(child.Subtitle, "· ")
		if al.AlbumID != "" {
			child.ProviderID, child.ProviderURI = al.AlbumID, "spotify:album:"+al.AlbumID
			child.SpeechSourceType, child.SpeechSourceRef = "spotify-browse-album", al.AlbumID
		} else {
			// no ID yet: the UI asks for the play target when it is tapped
			child.ProviderID = "ctx-" + al.Key
			child.ResolveKey = al.Key
			child.SpeechSourceType, child.SpeechSourceRef = "spotify-browse-album", "ctx-"+al.Key
		}
		items = append(items, child)
	}
	return items
}

var yearRE = regexp.MustCompile(`(?:year:)?\s*(\d{4})`)

// releaseYear extracts the year from go-librespot's release_date, which is the
// protobuf Date printed as "year:2022 month:10 day:3" (ISO dates work too).
func releaseYear(date string) string {
	if m := yearRE.FindStringSubmatch(date); m != nil {
		return m[1]
	}
	return ""
}

// albumTarget is what the UI plays for a tapped album without an ID.
type albumTarget struct {
	URI       string `json:"uri"`
	SkipToURI string `json:"skip_to_uri,omitempty"`
	Resolved  bool   `json:"resolved"` // true: a real album URI
}

var errNoCtxAlbum = errors.New("unknown album")

// resolveAlbumTarget returns the album URI for a derived album, looking the ID
// up once (one Web API request) and remembering it. If that fails, the artist
// context is played from the album's first track instead.
func (a *API) resolveAlbumTarget(ctx context.Context, artistID, key string) (albumTarget, error) {
	c, ok := a.loadCtxAlbums(artistID)
	if !ok {
		return albumTarget{}, errNoCtxAlbum
	}
	idx := -1
	for i, al := range c.Albums {
		if al.Key == key {
			idx = i
		}
	}
	if idx < 0 {
		return albumTarget{}, errNoCtxAlbum
	}
	al := c.Albums[idx]
	if al.AlbumID != "" {
		return albumTarget{URI: "spotify:album:" + al.AlbumID, Resolved: true}, nil
	}
	fallback := albumTarget{URI: "spotify:artist:" + artistID, SkipToURI: al.FirstTrack}
	if a.SpotifyWebAPI == nil || a.spotifyReady() != nil {
		return fallback, nil
	}
	track, err := a.SpotifyWebAPI.GetTrack(ctx, strings.TrimPrefix(al.FirstTrack, "spotify:track:"))
	if err != nil || track.Album.ID == "" {
		return fallback, nil
	}
	c.Albums[idx].AlbumID = track.Album.ID
	// every other derived album that shares nothing with this one stays as is
	a.saveCtxAlbums(artistID, c)
	return albumTarget{URI: "spotify:album:" + track.Album.ID, Resolved: true}, nil
}

func (a *API) registerSpotifyCtxAlbumRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/spotify/content/artist/{id}/album-target", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			Key string `json:"key"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		a.touchSpotifyUse()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		target, err := a.resolveAlbumTarget(ctx, r.PathValue("id"), input.Key)
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		jsonResponse(w, http.StatusOK, target)
	})
}
