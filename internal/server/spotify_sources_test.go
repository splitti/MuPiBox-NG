package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

const testAlbumEmbedHTML = `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"album","id":"alb1","uri":"spotify:album:alb1","name":"Embed Album","subtitle":"Interpret","visualIdentity":{"image":[{"url":"https://img.example/a.jpg","maxWidth":300,"maxHeight":300}]},"trackList":[{"uri":"spotify:track:t1","title":"Eins","subtitle":"Interpret","duration":1000},{"uri":"spotify:track:t2","title":"Zwei","subtitle":"Interpret","duration":2000}]}}}}}}</script>`

const testPlaylistEmbedHTML = `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"pl1","uri":"spotify:playlist:pl1","name":"Redaktion","coverArt":{"sources":[{"url":"https://img.example/p.jpg"}]},"trackList":[{"uri":"spotify:track:p1","title":"Hit","subtitle":"Band","duration":3000}]}}}}}}</script>`

type sourceFixture struct {
	api       *API
	apiCalls  atomic.Int64
	embCalls  atomic.Int64
	pageCalls atomic.Int64
	embStatus atomic.Int64
}

func newSourceFixture(t *testing.T) *sourceFixture {
	t.Helper()
	f := &sourceFixture{}
	f.embStatus.Store(200)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.apiCalls.Add(1)
		switch {
		case strings.HasPrefix(r.URL.Path, "/albums/alb1/tracks"):
			w.Write([]byte(`{"items":[{"id":"api-t","name":"Vom API","uri":"spotify:track:api-t"}],"next":null}`))
		case strings.HasPrefix(r.URL.Path, "/albums/alb1"):
			w.Write([]byte(`{"id":"alb1","name":"API Album","uri":"spotify:album:alb1","images":[{"url":"https://img.example/api.jpg","width":300}]}`))
		case strings.HasPrefix(r.URL.Path, "/tracks/b1"):
			w.Write([]byte(`{"id":"b1","name":"F2 Kapitel 1","uri":"spotify:track:b1","album":{"id":"alb-of-b1","name":"Folge 2"}}`))
		case strings.HasPrefix(r.URL.Path, "/artists/art1"):
			w.Write([]byte(`{"id":"art1","name":"API Artist","uri":"spotify:artist:art1","images":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	api, _ := spotifyContentTestAPI(t, apiMux)
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	emb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.embCalls.Add(1)
		if st := int(f.embStatus.Load()); st != 200 {
			w.WriteHeader(st)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/embed/") {
			f.pageCalls.Add(1)
		}
		switch {
		case r.URL.Path == "/embed/album/alb1":
			w.Write([]byte(testAlbumEmbedHTML))
		case r.URL.Path == "/embed/playlist/pl1":
			w.Write([]byte(testPlaylistEmbedHTML))
		case r.URL.Path == "/oembed":
			w.Write([]byte(`{"title":"Embed Artist","thumbnail_url":"https://img.example/art.jpg","thumbnail_width":300}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(emb.Close)
	api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(emb.URL)
	api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	f.api = api
	return f
}

func setSource(t *testing.T, a *API, source string) {
	t.Helper()
	if w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/spotify/metadata-source", `{"source":"`+source+`"}`); w.Code != 200 {
		t.Fatalf("set source %s: %d %s", source, w.Code, w.Body.String())
	}
}

func resolveURL(t *testing.T, a *API, url string) (int, spotifyResolveResponse) {
	t.Helper()
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/spotify/resolve", `{"url":"`+url+`"}`)
	var out spotifyResolveResponse
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// Default mode: names and covers come from the official oEmbed endpoint;
// without go-librespot (a Soloist box) track lists come from the embed page,
// not from the Web API (owner decision 2026-10-21).
func TestAutoModeUsesOEmbedForNamesAndEmbedPagesForTracks(t *testing.T) {
	f := newSourceFixture(t)
	code, res := resolveURL(t, f.api, "https://open.spotify.com/album/alb1")
	if code != 200 || res.ProviderName != "Embed Artist" || f.apiCalls.Load() != 0 {
		t.Fatalf("resolve via oEmbed: %d %+v apiCalls=%d", code, res, f.apiCalls.Load())
	}
	// The stub answers every oEmbed request with the same document; what
	// matters: names need no /embed/ page request.
	if f.pageCalls.Load() != 0 {
		t.Fatalf("names must come from oEmbed, not the embed page, got %d page reads", f.pageCalls.Load())
	}
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) != 2 || resp.Items[0].Name != "Eins" {
		t.Fatalf("tracks must come from the embed page in auto mode: %v %+v", err, resp.Items)
	}
	if f.apiCalls.Load() != 0 || f.pageCalls.Load() != 1 {
		t.Fatalf("one embed page, no Web API request: api=%d pages=%d", f.apiCalls.Load(), f.pageCalls.Load())
	}
}

// Opt-in "embed" mode: adding an album and opening it costs no Web API
// request; one embed page answers name, cover and the track list.
func TestEmbedModeAlbumResolveAndOpenNeedNoWebAPIRequest(t *testing.T) {
	f := newSourceFixture(t)
	setSource(t, f.api, "embed")
	code, res := resolveURL(t, f.api, "https://open.spotify.com/album/alb1")
	if code != 200 || res.ProviderName != "Embed Album" || res.Cover != "https://img.example/a.jpg" {
		t.Fatalf("resolve: %d %+v", code, res)
	}
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) != 2 || resp.Items[0].Name != "Eins" {
		t.Fatalf("children: %v %+v", err, resp.Items)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("no Web API request may be needed, got %d", f.apiCalls.Load())
	}
	if f.embCalls.Load() != 1 {
		t.Fatalf("one embed page must serve name, cover and tracks, got %d requests", f.embCalls.Load())
	}
}

// Spotify's own playlists are refused by the Web API in development mode; the
// embed page still delivers them.
func TestEmbedModePlaylistWorksWithoutWebAPI(t *testing.T) {
	f := newSourceFixture(t)
	setSource(t, f.api, "embed")
	f.api.SpotifyAuth = nil // Web API not even configured
	code, res := resolveURL(t, f.api, "spotify:playlist:pl1")
	if code != 200 || res.ProviderName != "Redaktion" {
		t.Fatalf("resolve without a Web API: %d %+v", code, res)
	}
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl1")
	if err != nil || len(resp.Items) != 1 || resp.Items[0].Name != "Hit" {
		t.Fatalf("children: %v %+v", err, resp.Items)
	}
}

func TestArtistResolveUsesOEmbedButAlbumListStaysWithWebAPI(t *testing.T) {
	f := newSourceFixture(t)
	code, res := resolveURL(t, f.api, "https://open.spotify.com/artist/art1")
	if code != 200 || res.ProviderName != "Embed Artist" || res.Cover != "https://img.example/art.jpg" || f.apiCalls.Load() != 0 {
		t.Fatalf("artist via oEmbed: %d %+v apiCalls=%d", code, res, f.apiCalls.Load())
	}
	f.api.SpotifyAuth = nil // an artist's albums need the Web API: not ready -> refused
	w := ttsRequest(t, f.api.Handler(), http.MethodGet, "/api/spotify/content/artist/art1/children", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("artist children need the Web API, got %d", w.Code)
	}
}

// If the embed source fails the Web API answers as before, and the paused
// source is not asked again.
func TestEmbedFailureFallsBackToWebAPI(t *testing.T) {
	f := newSourceFixture(t)
	setSource(t, f.api, "embed")
	f.embStatus.Store(http.StatusServiceUnavailable)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) != 1 || resp.Items[0].Name != "Vom API" {
		t.Fatalf("fallback: %v %+v", err, resp.Items)
	}
	if f.apiCalls.Load() == 0 {
		t.Fatal("the Web API must have answered")
	}
	before := f.embCalls.Load()
	code, res := resolveURL(t, f.api, "https://open.spotify.com/album/alb1")
	if code != 200 || res.ProviderName != "API Album" {
		t.Fatalf("resolve after failure: %d %+v", code, res)
	}
	if f.embCalls.Load() != before {
		t.Fatal("a paused embed source must not be asked again")
	}
	if f.api.spotifyEmbedView().BlockedUntil == "" {
		t.Fatal("the admin view must show the pause")
	}
}

func TestSourceApiOnlyNeverTouchesEmbed(t *testing.T) {
	f := newSourceFixture(t)
	if w := ttsRequest(t, f.api.Handler(), http.MethodPut, "/api/admin/spotify/metadata-source", `{"source":"api"}`); w.Code != 200 {
		t.Fatalf("switch: %d %s", w.Code, w.Body.String())
	}
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || resp.Items[0].Name != "Vom API" || f.embCalls.Load() != 0 {
		t.Fatalf("api-only: %v %+v embed calls=%d", err, resp.Items, f.embCalls.Load())
	}
	if w := ttsRequest(t, f.api.Handler(), http.MethodPut, "/api/admin/spotify/metadata-source", `{"source":"bogus"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid source must be rejected, got %d", w.Code)
	}
	if f.api.metadataSource() != "api" {
		t.Fatal("the source must be persisted")
	}
}

func bulkAdd(t *testing.T, a *API, urls ...string) []bulkResult {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"row_id": "spotify-row", "urls": urls})
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/spotify/content/bulk", string(body))
	if w.Code != 200 {
		t.Fatalf("bulk: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Results []bulkResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Results
}

// A list of album links is added without a single Web API request: names and
// covers come from oEmbed.
func TestBulkAddNeedsNoWebAPIRequest(t *testing.T) {
	f := newSourceFixture(t)
	res := bulkAdd(t, f.api,
		"https://open.spotify.com/album/AAAAAAAAAAAAAAAAAAAAA1",
		"spotify:album:AAAAAAAAAAAAAAAAAAAAA2",
		"https://open.spotify.com/intl-de/album/AAAAAAAAAAAAAAAAAAAAA3?si=x",
		"https://open.spotify.com/album/AAAAAAAAAAAAAAAAAAAAA1", // duplicate within the request
		"https://open.spotify.com/track/BBBBBBBBBBBBBBBBBBBBB1", // not supported
		"not a spotify link",
	)
	got := map[string]int{}
	for _, r := range res {
		got[r.Status]++
	}
	if got["added"] != 3 || got["exists"] != 1 || got["error"] != 2 {
		t.Fatalf("expected 3 added, 1 exists, 2 errors, got %v: %+v", got, res)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("a bulk add must not touch the Web API, got %d requests", f.apiCalls.Load())
	}
	items, err := f.api.Store.ListSpotifyContentItems("spotify-row")
	if err != nil || len(items) != 3 || items[0].ProviderType != "album" {
		t.Fatalf("stored items: %v %+v", err, items)
	}
}

// If oEmbed does not answer, the line fails; the Web API is not used as a
// quiet fallback (that is exactly the quota a bulk add is meant to spare).
func TestBulkAddNeverFallsBackToTheWebAPI(t *testing.T) {
	f := newSourceFixture(t)
	f.embStatus.Store(http.StatusServiceUnavailable)
	res := bulkAdd(t, f.api, "https://open.spotify.com/album/AAAAAAAAAAAAAAAAAAAAA1")
	if len(res) != 1 || res[0].Status != "error" {
		t.Fatalf("expected an error line: %+v", res)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("no Web API request may be made, got %d", f.apiCalls.Load())
	}
	if items, _ := f.api.Store.ListSpotifyContentItems("spotify-row"); len(items) != 0 {
		t.Fatalf("a failed line must not leave an item: %+v", items)
	}
}

func TestBulkAddLimitsRequestSize(t *testing.T) {
	f := newSourceFixture(t)
	urls := make([]string, 0, 26)
	for i := 0; i < 26; i++ {
		urls = append(urls, "spotify:album:AAAAAAAAAAAAAAAAAAAAA1")
	}
	body, _ := json.Marshal(map[string]any{"row_id": "spotify-row", "urls": urls})
	if w := ttsRequest(t, f.api.Handler(), http.MethodPost, "/api/admin/spotify/content/bulk", string(body)); w.Code != http.StatusBadRequest {
		t.Fatalf("26 links per request must be refused, got %d", w.Code)
	}
}

// ---- go-librespot as the source of track lists

type fakeLibrespot struct {
	srv     *httptest.Server
	calls   atomic.Int64
	noSess  atomic.Bool
	neverOK atomic.Bool
}

func newFakeLibrespot(t *testing.T, f *sourceFixture) *fakeLibrespot {
	t.Helper()
	l := &fakeLibrespot{}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/context/tracks" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		n := l.calls.Add(1)
		if l.noSess.Load() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		uri := r.URL.Query().Get("uri")
		if l.neverOK.Load() || n == 1 {
			w.Write([]byte(`{"uri":"` + uri + `","ready":false,"length":0,"cached":0,"tracks":[]}`))
			return
		}
		w.Write([]byte(`{"uri":"` + uri + `","ready":true,"length":2,"cached":2,"tracks":[` +
			`{"uri":"spotify:track:l1","track":{"name":"Vom Librespot 1","artist_names":["Erzähler"],"duration":1000,"track_number":1,"disc_number":1}},` +
			`{"uri":"spotify:track:l2","track":{"name":"Vom Librespot 2","artist_names":["Erzähler"],"duration":2000,"track_number":2,"disc_number":1}}]}`))
	}))
	t.Cleanup(l.srv.Close)
	f.api.Spotify = spotify.NewManager(l.srv.URL)
	return l
}

func shrinkLibrespotWaits(t *testing.T) {
	t.Helper()
	oldTap, oldBg, oldPoll := librespotTapWait, librespotBackgroundWait, librespotPoll
	librespotTapWait, librespotBackgroundWait, librespotPoll = 300*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { librespotTapWait, librespotBackgroundWait, librespotPoll = oldTap, oldBg, oldPoll })
}

// Album and playlist track lists come from go-librespot's internal API: no Web
// API request and no embed page.
func TestTrackListsComeFromLibrespotWithoutWebAPI(t *testing.T) {
	shrinkLibrespotWaits(t)
	f := newSourceFixture(t)
	l := newFakeLibrespot(t, f)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) != 2 || resp.Items[0].Name != "Vom Librespot 1" {
		t.Fatalf("album via go-librespot: %v %+v", err, resp.Items)
	}
	resp, err = f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl1")
	if err != nil || len(resp.Items) != 2 {
		t.Fatalf("playlist via go-librespot: %v %+v", err, resp.Items)
	}
	if f.apiCalls.Load() != 0 || f.pageCalls.Load() != 0 {
		t.Fatalf("no Web API request and no embed page may be needed: api=%d pages=%d", f.apiCalls.Load(), f.pageCalls.Load())
	}
	if l.calls.Load() < 2 {
		t.Fatal("go-librespot must have been asked")
	}
}

// Without a Connect session (the box was never selected in the Spotify app) the
// next source answers: the embed page, still no Web API request.
func TestNoLibrespotSessionFallsBackToTheEmbedPage(t *testing.T) {
	shrinkLibrespotWaits(t)
	f := newSourceFixture(t)
	l := newFakeLibrespot(t, f)
	l.noSess.Store(true)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) != 2 || resp.Items[0].Name != "Eins" || f.apiCalls.Load() != 0 {
		t.Fatalf("fallback: %v %+v api=%d", err, resp.Items, f.apiCalls.Load())
	}
}

func TestLibrespotTooSlowFallsBackAndApiOnlyModeSkipsIt(t *testing.T) {
	shrinkLibrespotWaits(t)
	f := newSourceFixture(t)
	l := newFakeLibrespot(t, f)
	l.neverOK.Store(true)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb1")
	if err != nil || len(resp.Items) == 0 || resp.Items[0].Name != "Eins" {
		t.Fatalf("a listing that is not ready in time must fall back: %v %+v", err, resp.Items)
	}
	l2 := newFakeLibrespot(t, f)
	setSource(t, f.api, "api")
	// the fixture's Web API answers 404 for an unknown playlist; what matters
	// is that go-librespot stays untouched in api-only mode
	_, _ = f.api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl-x")
	if l2.calls.Load() != 0 {
		t.Fatal("api-only mode must not ask go-librespot")
	}
}

// ---- artist albums derived from go-librespot's artist listing

func ctxTrackJSON(uri, name, album, release, cover, albumURI string) string {
	extra := ""
	if albumURI != "" {
		extra = `,"album_uri":"` + albumURI + `"`
	}
	return `{"uri":"` + uri + `","track":{"name":"` + name + `","artist_names":["Erzähler"],"album_name":"` + album + `","album_cover_url":"` + cover + `","release_date":"` + release + `","duration":1000,"track_number":1,"disc_number":1` + extra + `}}`
}

func newArtistListingFixture(t *testing.T, withAlbumURI bool) (*sourceFixture, *fakeLibrespot) {
	t.Helper()
	shrinkLibrespotWaits(t)
	f := newSourceFixture(t)
	l := &fakeLibrespot{}
	uri := func(id string) string {
		if withAlbumURI {
			return "spotify:album:" + id
		}
		return ""
	}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.calls.Add(1)
		if r.URL.Query().Get("uri") != "spotify:artist:art1" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte(`{"uri":"spotify:artist:art1","ready":true,"length":5,"cached":5,"tracks":[` +
			ctxTrackJSON("spotify:track:a1", "F1 Kapitel 1", "Folge 1", "year:2020 month:1 day:1", "https://img.example/1.jpg", uri("ALB1")) + "," +
			ctxTrackJSON("spotify:track:a2", "F1 Kapitel 2", "Folge 1", "year:2020 month:1 day:1", "https://img.example/1.jpg", uri("ALB1")) + "," +
			ctxTrackJSON("spotify:track:b1", "F2 Kapitel 1", "Folge 2", "2021-05-05", "https://img.example/2.jpg", uri("ALB2")) + "," +
			ctxTrackJSON("spotify:track:b2", "F2 Kapitel 2", "Folge 2", "2021-05-05", "https://img.example/2.jpg", uri("ALB2")) + "," +
			ctxTrackJSON("spotify:track:b3", "F2 Kapitel 3", "Folge 2", "2021-05-05", "https://img.example/2.jpg", uri("ALB2")) + `]}`))
	}))
	t.Cleanup(l.srv.Close)
	f.api.Spotify = spotify.NewManager(l.srv.URL)
	return f, l
}

// Opening an artist shows its albums, grouped from the artist listing, with no
// Web API request; the album ID is not needed to display them.
func TestArtistAlbumsFromLibrespotListingCostNoWebAPI(t *testing.T) {
	f, _ := newArtistListingFixture(t, false)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceArtist, "art1")
	if err != nil || !resp.Complete || len(resp.Items) != 2 {
		t.Fatalf("artist albums: %v %+v", err, resp)
	}
	a1, a2 := resp.Items[0], resp.Items[1]
	if a1.Name != "Folge 1" || a2.Name != "Folge 2" || a1.ResolveKey == "" || a1.ProviderURI != "" || a1.Cover != "https://img.example/1.jpg" {
		t.Fatalf("grouping/order: %+v %+v", a1, a2)
	}
	if !strings.Contains(a1.Subtitle, "2 Titel") || !strings.Contains(a2.Subtitle, "3 Titel") || !strings.HasPrefix(a1.Subtitle, "2020") {
		t.Fatalf("subtitle: %q / %q", a1.Subtitle, a2.Subtitle)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("no Web API request may be made, got %d", f.apiCalls.Load())
	}
}

// Once go-librespot reports album_uri the albums come with real IDs.
func TestArtistAlbumsUseRealIDsWhenLibrespotReportsThem(t *testing.T) {
	f, _ := newArtistListingFixture(t, true)
	resp, err := f.api.spotifyChildren(context.Background(), spotify.ResourceArtist, "art1")
	if err != nil || len(resp.Items) != 2 || resp.Items[0].ProviderURI != "spotify:album:ALB1" || resp.Items[0].ResolveKey != "" {
		t.Fatalf("real ids: %v %+v", err, resp.Items)
	}
}

// The album ID is looked up on the first tap (one Web API request) and then
// remembered; if that is not possible the artist is played from the album's
// first track.
func TestAlbumTargetResolvesOnceThenRemembers(t *testing.T) {
	f, _ := newArtistListingFixture(t, false)
	resp, _ := f.api.spotifyChildren(context.Background(), spotify.ResourceArtist, "art1")
	key := resp.Items[1].ResolveKey
	tapped := func() albumTarget {
		w := ttsRequest(t, f.api.Handler(), http.MethodPost, "/api/spotify/content/artist/art1/album-target", `{"key":"`+key+`"}`)
		if w.Code != 200 {
			t.Fatalf("album-target: %d %s", w.Code, w.Body.String())
		}
		var out albumTarget
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	first := tapped()
	if !first.Resolved || first.URI != "spotify:album:alb-of-b1" {
		t.Fatalf("first tap: %+v", first)
	}
	calls := f.apiCalls.Load()
	if calls != 1 {
		t.Fatalf("the first tap must cost exactly one Web API request, got %d", calls)
	}
	if again := tapped(); again != first || f.apiCalls.Load() != calls {
		t.Fatalf("the ID must be remembered: %+v (api calls %d)", again, f.apiCalls.Load())
	}
	// the next artist open already shows the learned ID
	resp, _ = f.api.spotifyChildren(context.Background(), spotify.ResourceArtist, "art1")
	if resp.Items[1].ProviderURI != "spotify:album:alb-of-b1" || resp.Items[0].ResolveKey == "" {
		t.Fatalf("learned id must be shown next time: %+v", resp.Items)
	}
}

func TestAlbumTargetFallsBackToArtistContextWithoutWebAPI(t *testing.T) {
	f, _ := newArtistListingFixture(t, false)
	resp, _ := f.api.spotifyChildren(context.Background(), spotify.ResourceArtist, "art1")
	f.api.SpotifyAuth = nil // Web API not usable
	w := ttsRequest(t, f.api.Handler(), http.MethodPost, "/api/spotify/content/artist/art1/album-target", `{"key":"`+resp.Items[1].ResolveKey+`"}`)
	var out albumTarget
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || out.Resolved || out.URI != "spotify:artist:art1" || out.SkipToURI != "spotify:track:b1" {
		t.Fatalf("fallback: %d %+v", w.Code, out)
	}
}

// A manual preload lists artists' albums through go-librespot: zero Web API
// requests, and the derived lists are cached for later taps.
func TestPreloadUsesLibrespotForArtistAlbums(t *testing.T) {
	f, _ := newArtistListingFixture(t, false)
	if _, err := f.api.Store.InsertSpotifyContentItem(storeArtistItem("art1")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.StartSpotifyPreload("albums"); err != nil {
		t.Fatal(err)
	}
	st := waitPreload(t, f.api)
	if st.Phase != "done" || st.ArtistsDone != 1 || st.AlbumsLoaded != 2 || st.Internal != 1 || st.Requests != 0 {
		t.Fatalf("preload result: %+v", st)
	}
	if f.apiCalls.Load() != 0 {
		t.Fatalf("no Web API request may be made, got %d", f.apiCalls.Load())
	}
	if c, ok := f.api.loadCtxAlbums("art1"); !ok || len(c.Albums) != 2 {
		t.Fatalf("the derived album list must be cached: %+v", c)
	}
}

// ---- warm-up when something is added

// Adding an artist right away loads its albums through go-librespot, caches the
// covers and queues the album titles for speech -- without any Web API request.
func TestAddingAnArtistWarmsAlbumsCoversAndSpeech(t *testing.T) {
	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	t.Cleanup(coverSrv.Close)
	shrinkLibrespotWaits(t)
	api, db, artworkDir := spotifyPrefetchTestAPI(t, http.NewServeMux())
	l := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"uri":"spotify:artist:art1","ready":true,"length":3,"cached":3,"tracks":[` +
			ctxTrackJSON("spotify:track:a1", "F1 K1", "Folge 1", "year:2020", coverSrv.URL+"/1.jpg", "") + "," +
			ctxTrackJSON("spotify:track:b1", "F2 K1", "Folge 2", "year:2021", coverSrv.URL+"/2.jpg", "") + "," +
			ctxTrackJSON("spotify:track:c1", "F3 K1", "Folge 3", "year:2022", coverSrv.URL+"/3.jpg", "") + `]}`))
	}))
	t.Cleanup(l.Close)
	api.Spotify = spotify.NewManager(l.URL)
	gen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("tts generation: %v %v", ok, err)
	}
	body := `{"row_id":"spotify-row","provider_type":"artist","provider_id":"art1","provider_uri":"spotify:artist:art1","provider_name":"Serie","display_name":"Serie"}`
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", body); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 5*time.Second, func() bool {
		c, ok := api.loadCtxAlbums("art1")
		return ok && len(c.Albums) == 3
	})
	waitForCondition(t, 5*time.Second, func() bool {
		entries, _ := os.ReadDir(artworkDir)
		return len(entries) >= 3
	})
	waitForCondition(t, 5*time.Second, func() bool {
		counts, err := db.CountTTSJobs(gen.ID)
		return err == nil && counts.Done >= 4 // the artist's own name + three album titles
	})
}

// Adding an album loads its track list (no Web API) and queues the titles.
func TestAddingAnAlbumWarmsTracksAndSpeech(t *testing.T) {
	shrinkLibrespotWaits(t)
	var apiCalls atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { apiCalls.Add(1); w.WriteHeader(http.StatusNotFound) })
	api, db, _ := spotifyPrefetchTestAPI(t, mux)
	l := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"uri":"spotify:album:alb9","ready":true,"length":2,"cached":2,"tracks":[` +
			ctxTrackJSON("spotify:track:t1", "Kapitel 1", "Album", "", "", "") + "," + ctxTrackJSON("spotify:track:t2", "Kapitel 2", "Album", "", "", "") + `]}`))
	}))
	t.Cleanup(l.Close)
	api.Spotify = spotify.NewManager(l.URL)
	gen, _, _ := db.CurrentTTSGeneration()
	item, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "album", ProviderID: "alb9", ProviderURI: "spotify:album:alb9", ProviderName: "Album", DisplayName: "Album"})
	if err != nil {
		t.Fatal(err)
	}
	api.warmAddedItem(item)
	waitForCondition(t, 5*time.Second, func() bool { return api.hasCached("album-tracks", "alb9") })
	waitForCondition(t, 5*time.Second, func() bool {
		counts, err := db.CountTTSJobs(gen.ID)
		return err == nil && counts.Done >= 2
	})
	if apiCalls.Load() != 0 {
		t.Fatalf("the warm-up must not use the Web API, got %d requests", apiCalls.Load())
	}
}

// Without a Connect session the warm-up reads the embed page instead: the
// track list is there before the first open, still without a Web API request.
func TestWarmUpWithoutSessionUsesTheEmbedPage(t *testing.T) {
	shrinkLibrespotWaits(t)
	f := newSourceFixture(t)
	l := newFakeLibrespot(t, f)
	l.noSess.Store(true)
	item, err := f.api.Store.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "album", ProviderID: "alb1", ProviderURI: "spotify:album:alb1", ProviderName: "A", DisplayName: "A"})
	if err != nil {
		t.Fatal(err)
	}
	f.api.warmAddedItem(item)
	time.Sleep(300 * time.Millisecond)
	if f.apiCalls.Load() != 0 || !f.api.hasCached("album-tracks", "alb1") {
		t.Fatalf("no session: track list from the embed page, no Web API request (api=%d)", f.apiCalls.Load())
	}
}

// A Soloist box (no go-librespot) preloads album track lists from the embed
// pages and counts them as such, not as Web API requests.
func TestPreloadCountsEmbedListsApartFromWebAPIRequests(t *testing.T) {
	f := newSourceFixture(t)
	if _, err := f.api.Store.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "album", ProviderID: "alb1", ProviderURI: "spotify:album:alb1", ProviderName: "A", DisplayName: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.StartSpotifyPreload(preloadTracks); err != nil {
		t.Fatal(err)
	}
	st := waitPreload(t, f.api)
	if st.Phase != "done" || st.Embed != 1 || st.Requests != 0 || f.apiCalls.Load() != 0 {
		t.Fatalf("preload %+v api=%d", st, f.apiCalls.Load())
	}
}

// An embed list at the page's cap may be cut: the tap returns 100
// immediately without exhausting the API budget. A separate background
// task (tested in spotify_playlist_cache_test.go) attempts completion.
func TestCutEmbedListReturnsPromptlyWithoutWebAPIBurst(t *testing.T) {
	f := newSourceFixture(t)
	items := make([]string, spotify.EmbedTrackListCap)
	for i := range items {
		items[i] = fmt.Sprintf(`{"uri":"spotify:track:x%d","title":"Titel %d","subtitle":"Band","duration":1000}`, i, i)
	}
	long := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"plLong","uri":"spotify:playlist:plLong","name":"Lang","trackList":[` + strings.Join(items, ",") + `]}}}}}}</script>`
	emb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(long)) }))
	t.Cleanup(emb.Close)
	f.api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(emb.URL)
	f.api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	tracks, source, err := f.api.fetchPlaylistTracksFrom(context.Background(), "plLong")
	if err != nil || len(tracks) != spotify.EmbedTrackListCap || source != listFromEmbed || f.apiCalls.Load() != 0 {
		t.Fatalf("err=%v tracks=%d source=%s api=%d", err, len(tracks), source, f.apiCalls.Load())
	}
}
