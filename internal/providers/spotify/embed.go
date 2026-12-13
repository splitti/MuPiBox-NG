package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Metadata without the Web API quota.
//
// open.spotify.com serves public embed pages (…/embed/album/{id}, …/playlist/…)
// whose __NEXT_DATA__ block carries name, cover and the complete track list,
// and an official public oEmbed endpoint returns title and thumbnail for
// artists, albums and playlists. Neither needs a token and neither counts
// against the Web API's per-app quota. What they cannot deliver is an
// artist's album list (the embed of an artist only has its top tracks) -- that
// stays with the Web API.
//
// The embed HTML is not a documented API: its structure can change without
// notice. So every parse is validated strictly (type, uri, non-empty name,
// track list present) and a failure is reported as an error the caller answers
// with the Web API fallback. Repeated failures or an HTTP 429/403 pause the
// embed source for a while (growing to 6 h) instead of hammering it.

const (
	embedBase            = "https://open.spotify.com"
	embedUserAgent       = "MuPiBox-NG (+https://github.com/splitti/MuPiBox-NG)"
	embedMinInterval     = 500 * time.Millisecond
	embedBackgroundGap   = 3 * time.Second
	embedSchemaFailLimit = 3
	embedBlockBase       = 10 * time.Minute
	embedBlockMax        = 6 * time.Hour
)

// ErrEmbedUnavailable wraps every reason the embed source could not deliver
// (blocked, parse failure, HTTP error): the caller falls back to the Web API.
var ErrEmbedUnavailable = errors.New("spotify embed unavailable")

// EmbedTrackListCap: an embed page lists at most this many tracks (a 150-track
// playlist showed 100 on 2026-10-21) and carries no total. A list this long
// may be cut, so it comes back with ErrEmbedTruncated: the caller tries the
// next source and keeps these tracks if that fails.
const EmbedTrackListCap = 100

// ErrEmbedTruncated marks a track list that may be incomplete; the returned
// metadata and tracks are still valid.
var ErrEmbedTruncated = fmt.Errorf("%w: track list may be cut at %d", ErrEmbedUnavailable, EmbedTrackListCap)

// EmbedStats is the embed source's state for the admin view.
type EmbedStats struct {
	RequestsHour int       `json:"requests_hour"`
	BlockedUntil time.Time `json:"-"`
	LastError    string    `json:"last_error,omitempty"`
}

// EmbedClient reads public embed pages and oEmbed documents.
type EmbedClient struct {
	http *http.Client
	base string
	now  func() time.Time

	mu            sync.Mutex
	minInterval   time.Duration
	backgroundGap time.Duration
	last          time.Time
	lastBG        time.Time
	requests      []time.Time
	blockedUntil  time.Time
	blockLevel    int
	schemaFails   int
	lastError     string

	flightMu sync.Mutex
	flights  map[string]*embedFlight
}

type embedFlight struct {
	done chan struct{}
	data []byte
	err  error
}

func NewEmbedClient() *EmbedClient {
	return &EmbedClient{http: &http.Client{Timeout: 10 * time.Second}, base: embedBase, now: time.Now,
		minInterval: embedMinInterval, backgroundGap: embedBackgroundGap}
}

// NewEmbedClientWithBaseURL points the client at a test server.
func NewEmbedClientWithBaseURL(base string) *EmbedClient {
	c := NewEmbedClient()
	c.base = strings.TrimRight(base, "/")
	return c
}

// SetSpacing overrides the request spacing (tests).
func (c *EmbedClient) SetSpacing(minInterval, backgroundGap time.Duration) {
	c.mu.Lock()
	c.minInterval, c.backgroundGap = minInterval, backgroundGap
	c.mu.Unlock()
}

// Stats returns the current state (request count of the last hour, pause).
func (c *EmbedClient) Stats() EmbedStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneLocked(now)
	st := EmbedStats{RequestsHour: len(c.requests), LastError: c.lastError}
	if c.blockedUntil.After(now) {
		st.BlockedUntil = c.blockedUntil
	}
	return st
}

func (c *EmbedClient) pruneLocked(now time.Time) {
	cutoff := now.Add(-time.Hour)
	i := 0
	for i < len(c.requests) && !c.requests[i].After(cutoff) {
		i++
	}
	c.requests = c.requests[i:]
}

// reserve hands out the next request slot (spacing like the Web API client,
// background slower) or reports the pause.
func (c *EmbedClient) reserve(background bool) (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.blockedUntil.After(now) {
		return 0, fmt.Errorf("%w: paused until %s (%s)", ErrEmbedUnavailable, c.blockedUntil.Format(time.RFC3339), c.lastError)
	}
	at := c.last.Add(c.minInterval)
	if background {
		if bg := c.lastBG.Add(c.backgroundGap); bg.After(at) {
			at = bg
		}
	}
	if at.Before(now) {
		at = now
	}
	c.last = at
	if background {
		c.lastBG = at
	}
	c.pruneLocked(now)
	c.requests = append(c.requests, at)
	return at.Sub(now), nil
}

// pause stops the source for retry (or an escalating default).
func (c *EmbedClient) pause(retry time.Duration, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if retry <= 0 {
		retry = embedBlockBase << c.blockLevel
		if c.blockLevel < 10 {
			c.blockLevel++
		}
	}
	if retry > embedBlockMax {
		retry = embedBlockMax
	}
	c.blockedUntil = c.now().Add(retry)
	c.lastError = reason
}

func (c *EmbedClient) success() {
	c.mu.Lock()
	c.schemaFails, c.blockLevel, c.lastError = 0, 0, ""
	c.mu.Unlock()
}

// schemaFailure counts a page that answered but did not have the expected
// structure; a few in a row pause the source.
func (c *EmbedClient) schemaFailure(err error) error {
	c.mu.Lock()
	c.schemaFails++
	fails := c.schemaFails
	c.lastError = err.Error()
	c.mu.Unlock()
	if fails >= embedSchemaFailLimit {
		c.pause(0, err.Error())
		c.mu.Lock()
		c.schemaFails = 0
		c.mu.Unlock()
	}
	return fmt.Errorf("%w: %v", ErrEmbedUnavailable, err)
}

// get fetches one URL, merging identical concurrent requests.
func (c *EmbedClient) get(ctx context.Context, rawURL string) ([]byte, error) {
	key := rawURL
	if isBackground(ctx) {
		key += "|background"
	}
	c.flightMu.Lock()
	if c.flights == nil {
		c.flights = map[string]*embedFlight{}
	}
	if f, ok := c.flights[key]; ok {
		c.flightMu.Unlock()
		select {
		case <-f.done:
			return f.data, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f := &embedFlight{done: make(chan struct{})}
	c.flights[key] = f
	c.flightMu.Unlock()
	f.data, f.err = c.doGet(ctx, rawURL)
	c.flightMu.Lock()
	delete(c.flights, key)
	c.flightMu.Unlock()
	close(f.done)
	return f.data, f.err
}

func (c *EmbedClient) doGet(ctx context.Context, rawURL string) ([]byte, error) {
	delay, err := c.reserve(isBackground(ctx))
	if err != nil {
		return nil, err
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", embedUserAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.mu.Lock()
		c.lastError = err.Error()
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: %v", ErrEmbedUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEmbedUnavailable, err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return body, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden || resp.StatusCode >= 500:
		retry := time.Duration(0)
		if secs, perr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); perr == nil && secs > 0 {
			retry = time.Duration(secs) * time.Second
		}
		reason := fmt.Sprintf("embed answered HTTP %d", resp.StatusCode)
		c.pause(retry, reason)
		return nil, fmt.Errorf("%w: %s", ErrEmbedUnavailable, reason)
	default: // 404 and similar: this entity has no embed, the source itself is fine
		return nil, fmt.Errorf("%w: embed answered HTTP %d", ErrEmbedUnavailable, resp.StatusCode)
	}
}

// ---------------------------------------------------------------- parsing

var nextDataRE = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__" type="application/json">(.*?)</script>`)

type embedImage struct {
	URL       string `json:"url"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	MaxWidth  int    `json:"maxWidth"`
	MaxHeight int    `json:"maxHeight"`
}

type embedEntity struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	URI      string `json:"uri"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	CoverArt *struct {
		Sources []embedImage `json:"sources"`
	} `json:"coverArt"`
	Visual struct {
		Image []embedImage `json:"image"`
	} `json:"visualIdentity"`
	TrackList *[]struct {
		URI      string `json:"uri"`
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Duration int64  `json:"duration"`
	} `json:"trackList"`
}

type embedPage struct {
	Props struct {
		PageProps struct {
			State struct {
				Data struct {
					Entity *embedEntity `json:"entity"`
				} `json:"data"`
			} `json:"state"`
		} `json:"pageProps"`
	} `json:"props"`
}

// parseEmbedEntity extracts and validates the entity of an embed page.
func parseEmbedEntity(html []byte, kind ResourceType, id string) (*embedEntity, error) {
	m := nextDataRE.FindSubmatch(html)
	if m == nil {
		return nil, errors.New("embed page has no __NEXT_DATA__")
	}
	var page embedPage
	if err := json.Unmarshal(m[1], &page); err != nil {
		return nil, fmt.Errorf("embed data is not valid JSON: %w", err)
	}
	e := page.Props.PageProps.State.Data.Entity
	if e == nil {
		return nil, errors.New("embed data has no entity")
	}
	if e.Type != string(kind) {
		return nil, fmt.Errorf("embed entity is a %q, expected %q", e.Type, kind)
	}
	if !strings.HasSuffix(e.URI, ":"+id) {
		return nil, fmt.Errorf("embed entity uri %q does not match id %q", e.URI, id)
	}
	if e.name() == "" {
		return nil, errors.New("embed entity has no name")
	}
	return e, nil
}

func (e *embedEntity) name() string {
	if e.Name != "" {
		return e.Name
	}
	return e.Title
}

// images returns the entity's cover images widest-first, as the Web API does
// (PreferredImage relies on that order).
func (e *embedEntity) images() []CatalogImage {
	var out []CatalogImage
	if e.CoverArt != nil {
		for _, s := range e.CoverArt.Sources {
			out = append(out, CatalogImage{URL: s.URL, Width: s.Width, Height: s.Height})
		}
	}
	for _, s := range e.Visual.Image {
		out = append(out, CatalogImage{URL: s.URL, Width: s.MaxWidth, Height: s.MaxHeight})
	}
	kept := out[:0]
	for _, im := range out {
		if strings.HasPrefix(im.URL, "https://") {
			kept = append(kept, im)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Width > kept[j].Width })
	return kept
}

func splitArtists(subtitle string) []CatalogArtist {
	var out []CatalogArtist
	for _, name := range strings.Split(subtitle, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, CatalogArtist{Name: name})
		}
	}
	return out
}

func (e *embedEntity) tracks() []CatalogTrack {
	var out []CatalogTrack
	if e.TrackList == nil {
		return out
	}
	n := 0
	for _, t := range *e.TrackList {
		const prefix = "spotify:track:"
		if !strings.HasPrefix(t.URI, prefix) || t.Title == "" {
			continue // episodes, local files and blanks are not playable tracks here
		}
		n++
		out = append(out, CatalogTrack{ID: strings.TrimPrefix(t.URI, prefix), Name: t.Title, URI: t.URI,
			DurationMS: t.Duration, TrackNumber: n, DiscNumber: 1, Artists: splitArtists(t.Subtitle)})
	}
	return out
}

func (c *EmbedClient) page(ctx context.Context, kind ResourceType, id string) (*embedEntity, error) {
	if !validSpotifyID.MatchString(id) {
		return nil, fmt.Errorf("%w: invalid id", ErrEmbedUnavailable)
	}
	body, err := c.get(ctx, fmt.Sprintf("%s/embed/%s/%s", c.base, kind, id))
	if err != nil {
		return nil, err
	}
	e, err := parseEmbedEntity(body, kind, id)
	if err != nil {
		return nil, c.schemaFailure(err)
	}
	c.success()
	return e, nil
}

var validSpotifyID = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// Album returns an album's metadata and complete track list from its embed
// page. The album must have at least one track (an empty list means the page
// structure changed).
func (c *EmbedClient) Album(ctx context.Context, id string) (CatalogAlbum, []CatalogTrack, error) {
	e, err := c.page(ctx, ResourceAlbum, id)
	if err != nil {
		return CatalogAlbum{}, nil, err
	}
	tracks := e.tracks()
	if len(tracks) == 0 {
		return CatalogAlbum{}, nil, c.schemaFailure(errors.New("embed album has no tracks"))
	}
	for i := range tracks {
		if len(tracks[i].Artists) == 0 {
			tracks[i].Artists = splitArtists(e.Subtitle)
		}
	}
	album := CatalogAlbum{ID: id, Name: e.name(), URI: "spotify:album:" + id, Images: e.images(),
		TotalTracks: len(tracks), Artists: splitArtists(e.Subtitle)}
	// Spotify can include a track without a title or a non-music item
	// among its first 100 embed positions. Judge possible truncation by
	// RAW positions, not by the filtered playable track count.
	if e.TrackList != nil && len(*e.TrackList) >= EmbedTrackListCap {
		return album, tracks, ErrEmbedTruncated
	}
	return album, tracks, nil
}

// Playlist returns a playlist's metadata and track list from its embed page
// (also for Spotify's own playlists, which the Web API refuses in development
// mode).
func (c *EmbedClient) Playlist(ctx context.Context, id string) (CatalogPlaylist, []CatalogTrack, error) {
	e, err := c.page(ctx, ResourcePlaylist, id)
	if err != nil {
		return CatalogPlaylist{}, nil, err
	}
	if e.TrackList == nil {
		return CatalogPlaylist{}, nil, c.schemaFailure(errors.New("embed playlist has no trackList"))
	}
	pl, tracks := CatalogPlaylist{ID: id, Name: e.name(), URI: "spotify:playlist:" + id, Images: e.images()}, e.tracks()
	// Judge truncation by Spotify's raw embed positions: an untitled or
	// unplayable entry can yield 99 displayed tracks from 100 positions.
	if len(*e.TrackList) >= EmbedTrackListCap {
		return pl, tracks, ErrEmbedTruncated
	}
	return pl, tracks, nil
}

// OEmbedInfo is the public oEmbed answer for any resource.
type OEmbedInfo struct {
	Title          string `json:"title"`
	ThumbnailURL   string `json:"thumbnail_url"`
	ThumbnailWidth int    `json:"thumbnail_width"`
}

// OEmbed returns title and thumbnail for the Spotify resource types whose
// oEmbed identity is stable enough for MuPiBox. Shows are intentionally not
// accepted: Spotify can answer a Show URL with the latest episode metadata,
// which is not a safe identity for a persisted Show card.
func (c *EmbedClient) OEmbed(ctx context.Context, kind ResourceType, id string) (OEmbedInfo, error) {
	if kind != ResourceArtist && kind != ResourceAlbum && kind != ResourcePlaylist {
		return OEmbedInfo{}, fmt.Errorf("%w: unsupported resource type %q", ErrEmbedUnavailable, kind)
	}
	if !validSpotifyID.MatchString(id) {
		return OEmbedInfo{}, fmt.Errorf("%w: invalid id", ErrEmbedUnavailable)
	}
	body, err := c.get(ctx, c.base+"/oembed?url="+url.QueryEscape("spotify:"+string(kind)+":"+id))
	if err != nil {
		return OEmbedInfo{}, err
	}
	var info OEmbedInfo
	if err := json.Unmarshal(body, &info); err != nil || strings.TrimSpace(info.Title) == "" {
		return OEmbedInfo{}, c.schemaFailure(errors.New("oembed answer has no title"))
	}
	c.success()
	return info, nil
}
