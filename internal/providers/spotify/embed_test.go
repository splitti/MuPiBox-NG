package spotify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func embedPageHTML(entity string) string {
	return `<html><head></head><body><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":` + entity + `}}}}}</script></body></html>`
}

const albumEntity = `{"type":"album","id":"alb1","uri":"spotify:album:alb1","name":"Starboy","title":"Starboy","subtitle":"The Weeknd",
"visualIdentity":{"image":[{"url":"https://img.example/64.jpg","maxWidth":64,"maxHeight":64},{"url":"https://img.example/300.jpg","maxWidth":300,"maxHeight":300}]},
"trackList":[{"uri":"spotify:track:t1","title":"Starboy","subtitle":"The Weeknd, Daft Punk","duration":230453},
{"uri":"spotify:track:t2","title":"Party Monster","subtitle":"","duration":249000},
{"uri":"spotify:episode:e1","title":"An episode","subtitle":"x","duration":1}]}`

const playlistEntity = `{"type":"playlist","id":"pl1","uri":"spotify:playlist:pl1","name":"Kinderlieder","title":"Kinderlieder",
"coverArt":{"sources":[{"url":"https://img.example/pl.jpg","width":null,"height":null}]},
"trackList":[{"uri":"spotify:track:a","title":"Eins","subtitle":"Chor","duration":1000},{"uri":"spotify:track:b","title":"Zwei","subtitle":"Chor","duration":2000}]}`

func newEmbedTestClient(t *testing.T, h http.HandlerFunc) (*EmbedClient, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := NewEmbedClientWithBaseURL(srv.URL)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	return c, srv
}

func TestEmbedAlbumParsesMetadataAndTracks(t *testing.T) {
	var ua string
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		if r.URL.Path != "/embed/album/alb1" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write([]byte(embedPageHTML(albumEntity)))
	})
	album, tracks, err := c.Album(context.Background(), "alb1")
	if err != nil {
		t.Fatal(err)
	}
	if album.Name != "Starboy" || album.URI != "spotify:album:alb1" || album.TotalTracks != 2 {
		t.Fatalf("album: %+v", album)
	}
	if len(album.Images) != 2 || album.Images[0].Width != 300 {
		t.Fatalf("images must be widest-first: %+v", album.Images)
	}
	if got := PreferredImage(album.Images, 300); got != "https://img.example/300.jpg" {
		t.Fatalf("preferred image: %s", got)
	}
	if len(tracks) != 2 {
		t.Fatalf("episodes must be skipped, got %d tracks", len(tracks))
	}
	if tracks[0].ID != "t1" || tracks[0].DurationMS != 230453 || tracks[0].TrackNumber != 1 ||
		len(tracks[0].Artists) != 2 || tracks[0].Artists[1].Name != "Daft Punk" {
		t.Fatalf("track 1: %+v", tracks[0])
	}
	if len(tracks[1].Artists) != 1 || tracks[1].Artists[0].Name != "The Weeknd" {
		t.Fatalf("a track without its own artists falls back to the album artist: %+v", tracks[1])
	}
	if !strings.Contains(ua, "MuPiBox-NG") {
		t.Fatalf("an honest user agent must be sent, got %q", ua)
	}
}

func TestEmbedPlaylist(t *testing.T) {
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(embedPageHTML(playlistEntity))) })
	pl, tracks, err := c.Playlist(context.Background(), "pl1")
	if err != nil || pl.Name != "Kinderlieder" || len(tracks) != 2 || pl.Images[0].URL != "https://img.example/pl.jpg" {
		t.Fatalf("%v %+v %v", err, pl, tracks)
	}
}

func TestEmbedRejectsUnexpectedStructure(t *testing.T) {
	cases := map[string]string{
		"wrong type":       strings.Replace(albumEntity, `"type":"album"`, `"type":"artist"`, 1),
		"other entity":     strings.Replace(albumEntity, `spotify:album:alb1`, `spotify:album:other`, 1),
		"no name":          strings.Replace(strings.Replace(albumEntity, `"name":"Starboy"`, `"name":""`, 1), `"title":"Starboy"`, `"title":""`, 1),
		"album no tracks":  strings.Replace(albumEntity, `"trackList":[`, `"trackList":[],"x":[`, 1),
		"tracklist absent": strings.Replace(albumEntity, `"trackList"`, `"other"`, 1),
	}
	for name, entity := range cases {
		c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(embedPageHTML(entity))) })
		if _, _, err := c.Album(context.Background(), "alb1"); !errors.Is(err, ErrEmbedUnavailable) {
			t.Fatalf("%s: expected ErrEmbedUnavailable, got %v", name, err)
		}
	}
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>changed</html>")) })
	if _, _, err := c.Album(context.Background(), "alb1"); !errors.Is(err, ErrEmbedUnavailable) {
		t.Fatalf("missing __NEXT_DATA__: %v", err)
	}
}

func TestEmbedPausesAfterRepeatedStructureFailures(t *testing.T) {
	calls := 0
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte("<html>changed</html>")) })
	for i := 0; i < embedSchemaFailLimit; i++ {
		c.Album(context.Background(), "alb1")
	}
	if st := c.Stats(); st.BlockedUntil.IsZero() || st.LastError == "" {
		t.Fatalf("the source must pause after %d structure failures: %+v", embedSchemaFailLimit, st)
	}
	before := calls
	if _, _, err := c.Album(context.Background(), "alb1"); !errors.Is(err, ErrEmbedUnavailable) || calls != before {
		t.Fatalf("a paused source must not be asked: err=%v calls %d->%d", err, before, calls)
	}
}

func TestEmbedHonoursRateLimitAnswer(t *testing.T) {
	calls := 0
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "1800")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	if _, _, err := c.Album(context.Background(), "alb1"); !errors.Is(err, ErrEmbedUnavailable) {
		t.Fatal(err)
	}
	st := c.Stats()
	if until := time.Until(st.BlockedUntil); until < 29*time.Minute || until > 31*time.Minute {
		t.Fatalf("Retry-After must be honoured, paused for %s", until)
	}
	c.Album(context.Background(), "alb1")
	if calls != 1 {
		t.Fatalf("no request while paused, got %d", calls)
	}
}

func TestEmbedNotFoundDoesNotPauseTheSource(t *testing.T) {
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if _, _, err := c.Album(context.Background(), "alb1"); !errors.Is(err, ErrEmbedUnavailable) {
		t.Fatal(err)
	}
	if !c.Stats().BlockedUntil.IsZero() {
		t.Fatal("a 404 (entity without embed) must not pause the whole source")
	}
}

func TestOEmbed(t *testing.T) {
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oembed" || r.URL.Query().Get("url") != "spotify:artist:art1" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		w.Write([]byte(`{"title":"The Beatles","thumbnail_url":"https://img.example/t.jpg","thumbnail_width":300}`))
	})
	info, err := c.OEmbed(context.Background(), ResourceArtist, "art1")
	if err != nil || info.Title != "The Beatles" || info.ThumbnailWidth != 300 {
		t.Fatalf("%v %+v", err, info)
	}
	if _, err := c.OEmbed(context.Background(), ResourceArtist, "bad id!"); !errors.Is(err, ErrEmbedUnavailable) {
		t.Fatalf("an invalid id must not reach the network: %v", err)
	}
}

func TestOEmbedRejectsSpotifyShowIdentity(t *testing.T) {
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("Spotify Show oEmbed must not reach the network")
	})
	if _, err := c.OEmbed(context.Background(), ResourceShow, "show1"); !errors.Is(err, ErrEmbedUnavailable) {
		t.Fatalf("expected Shows to bypass oEmbed, got %v", err)
	}
}

func TestEmbedSharesIdenticalConcurrentRequestsAndSpacesBackground(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		w.Write([]byte(embedPageHTML(albumEntity)))
	})
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); c.Album(context.Background(), "alb1") }()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	mu.Lock()
	if calls != 1 {
		t.Fatalf("identical concurrent embed requests must share one call, got %d", calls)
	}
	mu.Unlock()
	c.SetSpacing(time.Millisecond, 60*time.Millisecond)
	bg := WithBackground(context.Background())
	start := time.Now()
	for i := 0; i < 3; i++ {
		c.OEmbed(bg, ResourceArtist, "art1")
	}
	if time.Since(start) < 110*time.Millisecond {
		t.Fatalf("background embed requests must be spaced, took %s", time.Since(start))
	}
}

func TestContextTracksClientAndWait(t *testing.T) {
	calls := 0
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/context/tracks" || r.URL.Query().Get("uri") != "spotify:album:alb1" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		calls++
		switch {
		case calls == 1: // enumeration just started
			w.Write([]byte(`{"uri":"spotify:album:alb1","ready":false,"length":0,"cached":0,"tracks":[]}`))
		case calls == 2: // listed, metadata still being swept
			w.Write([]byte(`{"uri":"spotify:album:alb1","ready":true,"length":3,"cached":1,"tracks":[{"uri":"spotify:track:t1","track":{"name":"Eins","artist_names":["A","B"],"duration":1000,"track_number":1,"disc_number":1,"album_cover_url":"https://img.example/c.jpg"}},{"uri":"spotify:track:t2","track":null},{"uri":"spotify:episode:e1","track":null}]}`))
		default:
			w.Write([]byte(`{"uri":"spotify:album:alb1","ready":true,"length":3,"cached":3,"tracks":[{"uri":"spotify:track:t1","track":{"name":"Eins","artist_names":["A","B"],"duration":1000,"track_number":1,"disc_number":1,"album_cover_url":"https://img.example/c.jpg"}},{"uri":"spotify:track:t2","track":{"name":"Zwei","artist_names":["A"],"duration":2000,"track_number":0,"disc_number":0}},{"uri":"spotify:episode:e1","track":{"name":"Episode","artist_names":["x"],"duration":5}}]}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	tracks, cover, err := WaitContextTracks(context.Background(), c, "spotify:album:alb1", 5*time.Second, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(tracks) != 2 || cover != "https://img.example/c.jpg" {
		t.Fatalf("must poll until every entry has metadata and skip episodes: calls=%d tracks=%+v cover=%q", calls, tracks, cover)
	}
	if tracks[0].ID != "t1" || len(tracks[0].Artists) != 2 || tracks[1].TrackNumber != 2 || tracks[1].DiscNumber != 1 {
		t.Fatalf("mapping: %+v", tracks)
	}
	status = http.StatusNoContent
	if _, err := c.ContextTracks(context.Background(), "spotify:album:alb1"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("204 = no session, got %v", err)
	}
	status = http.StatusNotFound
	if _, err := c.ContextTracks(context.Background(), "spotify:album:alb1"); !errors.Is(err, ErrContextTracksUnavailable) {
		t.Fatalf("404 = listing disabled, got %v", err)
	}
	status = http.StatusOK
	calls = 0
	// never becomes ready: gives up in time
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"uri":"u","ready":false,"length":0,"cached":0,"tracks":[]}`))
	}))
	defer srv2.Close()
	if _, _, err := WaitContextTracks(context.Background(), NewClient(srv2.URL), "u", 60*time.Millisecond, 10*time.Millisecond); err == nil {
		t.Fatal("a listing that never gets ready must time out")
	}
}

func TestWaitContextEpisodesKeepsEpisodesAndSkipsTracks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/context/tracks" || r.URL.Query().Get("uri") != "spotify:show:show1" {
			t.Fatalf("unexpected request %s", r.URL.String())
		}
		w.Write([]byte(`{"uri":"spotify:show:show1","ready":true,"length":3,"cached":3,"tracks":[
			{"uri":"spotify:episode:e1","track":{"name":"Folge 1","duration":123000,"release_date":"2026-10-01","album_cover_url":"https://img.example/e1.jpg"}},
			{"uri":"spotify:track:t1","track":{"name":"Song","duration":1000}},
			{"uri":"spotify:episode:e2","track":{"name":"Folge 2","duration":456000}}
		]}`))
	}))
	defer srv.Close()
	episodes, err := WaitContextEpisodes(context.Background(), NewClient(srv.URL), "spotify:show:show1", time.Second, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 2 || episodes[0].ID != "e1" || episodes[1].ID != "e2" {
		t.Fatalf("expected only Spotify episodes, got %#v", episodes)
	}
	if episodes[0].DurationMS != 123000 || episodes[0].ReleaseDate != "2026-10-01" || PreferredImage(episodes[0].Images, 0) != "https://img.example/e1.jpg" {
		t.Fatalf("episode metadata lost: %#v", episodes[0])
	}
}

// An embed page lists at most EmbedTrackListCap tracks: such a list comes back
// flagged as possibly cut, with its tracks, and does not pause the source.
func TestEmbedLongTrackListIsFlaggedAsPossiblyCut(t *testing.T) {
	items := make([]string, EmbedTrackListCap)
	for i := range items {
		items[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":"Kapitel %d","subtitle":"Erzähler","duration":1000}`, i, i+1)
	}
	entity := `{"type":"playlist","id":"pl1","uri":"spotify:playlist:pl1","name":"Lang","title":"Lang","trackList":[` + strings.Join(items, ",") + `]}`
	c, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(embedPageHTML(entity))) })
	pl, tracks, err := c.Playlist(context.Background(), "pl1")
	if !errors.Is(err, ErrEmbedTruncated) || !errors.Is(err, ErrEmbedUnavailable) || len(tracks) != EmbedTrackListCap || pl.Name != "Lang" {
		t.Fatalf("%v %q %d", err, pl.Name, len(tracks))
	}
	if _, _, err := c.Playlist(context.Background(), "pl1"); !errors.Is(err, ErrEmbedTruncated) {
		t.Fatalf("a cut list must not pause the source: %v", err)
	}
}

// Regression from a real 9,916-item Spotify playlist: the Embed contains
// 100 raw positions but one entry has an empty title. Previously the
// filtered 99 playable rows were incorrectly marked complete.
func TestPlaylistEmbedRaw100PositionsWithOneUntitledTrackIsIncomplete(t *testing.T) {
	entries := make([]string, EmbedTrackListCap)
	for i := range entries {
		title := fmt.Sprintf("Track %d", i)
		if i == 73 {
			title = ""
		}
		entries[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":%q,"subtitle":"Test","duration":1000}`, i, title)
	}
	entity := `{"type":"playlist","id":"pl1","uri":"spotify:playlist:pl1","name":"Long list","trackList":[` + strings.Join(entries, ",") + `]}`
	client, _ := newEmbedTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(embedPageHTML(entity)))
	})
	_, tracks, err := client.Playlist(context.Background(), "pl1")
	if !errors.Is(err, ErrEmbedTruncated) || len(tracks) != 99 {
		t.Fatalf("100 embed positions with an untitled track: tracks=%d err=%v", len(tracks), err)
	}
}
