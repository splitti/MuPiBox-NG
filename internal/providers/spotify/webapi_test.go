package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseURLHandlesLocaleSegments(t *testing.T) {
	cases := map[string]struct {
		wantType ResourceType
		wantID   string
	}{
		"https://open.spotify.com/intl-de/artist/0vLsqW05dyLvjuKKftAEGA":        {ResourceArtist, "0vLsqW05dyLvjuKKftAEGA"},
		"https://open.spotify.com/artist/0vLsqW05dyLvjuKKftAEGA":                {ResourceArtist, "0vLsqW05dyLvjuKKftAEGA"},
		"https://open.spotify.com/intl-de/artist/0vLsqW05dyLvjuKKftAEGA?si=abc": {ResourceArtist, "0vLsqW05dyLvjuKKftAEGA"},
		"https://open.spotify.com/album/1a2b3c":                                 {ResourceAlbum, "1a2b3c"},
		"https://open.spotify.com/playlist/xyz":                                 {ResourcePlaylist, "xyz"},
		"https://open.spotify.com/intl-de/show/show123?si=abc":                  {ResourceShow, "show123"},
		"spotify:artist:0vLsqW05dyLvjuKKftAEGA":                                 {ResourceArtist, "0vLsqW05dyLvjuKKftAEGA"},
		"spotify:album:1a2b3c":                                                  {ResourceAlbum, "1a2b3c"},
		"spotify:show:show123":                                                  {ResourceShow, "show123"},
	}
	for input, want := range cases {
		gotType, gotID, err := ParseURL(input)
		if err != nil {
			t.Errorf("ParseURL(%q): unexpected error %v", input, err)
			continue
		}
		if gotType != want.wantType || gotID != want.wantID {
			t.Errorf("ParseURL(%q) = (%q,%q), want (%q,%q)", input, gotType, gotID, want.wantType, want.wantID)
		}
	}
}

func TestParseURLRejectsNonSpotifyURLs(t *testing.T) {
	for _, input := range []string{
		"https://example.com/artist/123",
		"not a url at all",
		"https://open.spotify.com/",
		"https://open.spotify.com/intl-de/",
		"",
	} {
		if _, _, err := ParseURL(input); err == nil {
			t.Errorf("ParseURL(%q): expected an error", input)
		}
	}
}

func staticToken(ctx context.Context) (string, error) { return "test-token", nil }

func patchWebAPIBase(t *testing.T, base string) {
	t.Helper()
	original := webAPIBase
	webAPIBase = base
	t.Cleanup(func() { webAPIBase = original })
}

func TestSearchCatalogParsesArtistsAlbumsPlaylistsAndShows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("q"); got != "Die drei ???" {
			t.Fatalf("unexpected query %q", got)
		}
		if got := r.URL.Query().Get("type"); got != "artist,album,playlist,show" {
			t.Fatalf("unexpected types %q", got)
		}
		w.Write([]byte(`{
			"artists":{"items":[{"id":"artist1","name":"Die drei ???","uri":"spotify:artist:artist1","images":[{"url":"https://x/artist.jpg","width":300}]}]},
			"albums":{"items":[{"id":"album1","name":"Folge 1","uri":"spotify:album:album1","images":[{"url":"https://x/album.jpg","width":300}],"artists":[{"id":"artist1","name":"Die drei ???"}]}]},
			"playlists":{"items":[{"id":"playlist1","name":"Die drei ??? Mix","uri":"spotify:playlist:playlist1","images":[{"url":"https://x/list.jpg","width":300}]}]},
			"shows":{"items":[{"id":"show1","name":"Die drei ??? Podcast","uri":"spotify:show:show1","publisher":"Kosmos","images":[{"url":"https://x/show.jpg","width":300}]}]}
		}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	result, err := c.SearchCatalog(context.Background(), "Die drei ???", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Artists) != 1 || result.Artists[0].ID != "artist1" ||
		len(result.Albums) != 1 || result.Albums[0].ID != "album1" ||
		len(result.Playlists) != 1 || result.Playlists[0].ID != "playlist1" ||
		len(result.Shows) != 1 || result.Shows[0].ID != "show1" || result.Shows[0].Publisher != "Kosmos" {
		t.Fatalf("unexpected search result: %#v", result)
	}
}

func TestGetArtistParsesResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/artists/0vLsqW05dyLvjuKKftAEGA" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Fatalf("unexpected Authorization header %q", got)
		}
		w.Write([]byte(`{"id":"0vLsqW05dyLvjuKKftAEGA","name":"Die drei ??? Kids","uri":"spotify:artist:0vLsqW05dyLvjuKKftAEGA","images":[{"url":"https://x/large.jpg","width":640,"height":640},{"url":"https://x/small.jpg","width":64,"height":64}]}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	artist, err := c.GetArtist(context.Background(), "0vLsqW05dyLvjuKKftAEGA")
	if err != nil {
		t.Fatal(err)
	}
	if artist.Name != "Die drei ??? Kids" {
		t.Fatalf("unexpected artist: %#v", artist)
	}
	if got := PreferredImage(artist.Images, 100); got != "https://x/large.jpg" {
		t.Fatalf("expected the >=100px image, got %q", got)
	}
	if got := PreferredImage(artist.Images, 1000); got != "https://x/large.jpg" {
		t.Fatalf("expected the fallback largest available image when none meet the bound, got %q", got)
	}
}

func TestGetArtistAlbumsFollowsPaginationAndDedupes(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Write([]byte(`{"items":[{"id":"a1","name":"Folge 1","release_date":"2020-01-01"},{"id":"a1-remaster","name":"Folge 1","release_date":"2020-01-01"}],"next":"https://api.spotify.com/v1/artists/x/albums?offset=50"}`))
			return
		}
		w.Write([]byte(`{"items":[{"id":"a2","name":"Folge 2","release_date":"2020-02-01"}],"next":null}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	albums, err := c.GetArtistAlbums(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("expected pagination to follow the next page, got %d calls", calls)
	}
	if len(albums) != 2 {
		t.Fatalf("expected duplicate re-release deduped, got %d albums: %#v", len(albums), albums)
	}
}

func TestGetPlaylistTracksSkipsNilTracks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[{"track":{"id":"t1","name":"Song"}},{"track":null},{"track":{"id":"","name":"local file"}}],"next":null}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	tracks, err := c.GetPlaylistTracks(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].ID != "t1" {
		t.Fatalf("expected only the one real track, got %#v", tracks)
	}
}

func TestGetSurfacesRateLimitErrorWhenRetryAfterTooLong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	_, err := c.GetArtist(context.Background(), "x")
	if err == nil {
		t.Fatal("expected a rate-limit error when Retry-After exceeds the wait cap")
	}
}

func TestGetRetriesOnceAfterShortRetryAfter(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"id":"x","name":"Retried Artist"}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	artist, err := c.GetArtist(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || artist.Name != "Retried Artist" {
		t.Fatalf("expected exactly one retry to succeed, got %d calls, artist=%#v", calls, artist)
	}
}

func TestGetDoesNotRetryTwice(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	_, err := c.GetArtist(context.Background(), "x")
	if err == nil {
		t.Fatal("expected an error after the single retry also rate-limits")
	}
	if calls != 2 {
		t.Fatalf("expected exactly 2 attempts (1 retry), got %d", calls)
	}
}

func TestRateLimitBlocksFurtherRequestsWithoutNetwork(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	var hooked time.Time
	c.SetRateLimitHook(func(until time.Time) { hooked = until })
	if _, err := c.GetArtist(context.Background(), "x"); err == nil {
		t.Fatal("expected rate-limit error")
	}
	if hooked.IsZero() || c.BlockedUntil().IsZero() {
		t.Fatal("expected hook and BlockedUntil to be set after a 429")
	}
	for i := 0; i < 5; i++ {
		_, err := c.GetAlbum(context.Background(), "y")
		if rl, ok := IsRateLimited(err); !ok || rl.RetryAfter() < 59*time.Minute {
			t.Fatalf("expected an immediate RateLimitError, got %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("blocked client must not hit the network again, got %d calls", calls)
	}
}

func TestRestoreBlockPreventsRequests(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.RestoreBlock(time.Now().Add(time.Hour))
	if _, err := c.GetArtist(context.Background(), "x"); err == nil || calls != 0 {
		t.Fatalf("restored block must stop requests before the network: err=%v calls=%d", err, calls)
	}
}

func TestMissingRetryAfterBlocksInsteadOfRetryingImmediately(t *testing.T) {
	if d := retryAfterDuration(""); d < 30*time.Second {
		t.Fatalf("missing Retry-After must block for a meaningful time, got %s", d)
	}
}

func TestRequestsAreSpacedAndBackgroundIsSlower(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"x","name":"A"}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(40*time.Millisecond, 120*time.Millisecond)
	start := time.Now()
	for i := 0; i < 4; i++ {
		if _, err := c.GetArtist(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 110*time.Millisecond {
		t.Fatalf("4 interactive requests must be spaced >=3*40ms, took %s", elapsed)
	}
	bg := WithBackground(context.Background())
	start = time.Now()
	for i := 0; i < 3; i++ {
		if _, err := c.GetArtist(bg, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 230*time.Millisecond {
		t.Fatalf("3 background requests must be spaced >=2*120ms, took %s", elapsed)
	}
}

func TestGetPlaylistTracksUsesItemsEndpointAndNewItemShape(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"items":[{"item":{"id":"t1","name":"New shape"}},{"track":{"id":"t2","name":"Old shape"}},{"item":null}],"next":null}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	tracks, err := c.GetPlaylistTracks(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/playlists/p1/items" {
		t.Fatalf("expected the /items endpoint, got %q", gotPath)
	}
	if len(tracks) != 2 || tracks[0].ID != "t1" || tracks[1].ID != "t2" {
		t.Fatalf("expected both item shapes to be read, got %#v", tracks)
	}
}

func TestRateLimitSlowsDownAndRecoversSlowly(t *testing.T) {
	c := NewWebAPIClient(staticToken)
	now := time.Now()
	c.now = func() time.Time { return now }
	if c.SlowdownFactor() != 1 {
		t.Fatalf("fresh client must run at normal pace, got %v", c.SlowdownFactor())
	}
	c.block(time.Second, "")
	if c.SlowdownFactor() != 2 {
		t.Fatalf("first 429 must double the spacing, got %v", c.SlowdownFactor())
	}
	now = now.Add(2 * time.Second)
	c.block(time.Second, "")
	if c.SlowdownFactor() != 4 {
		t.Fatalf("second 429 must double again, got %v", c.SlowdownFactor())
	}
	now = now.Add(31 * time.Minute)
	if f := c.SlowdownFactor(); f != 2 {
		t.Fatalf("the factor must halve per 30 quiet minutes, got %v", f)
	}
	for i := 0; i < 6; i++ {
		now = now.Add(time.Second)
		c.block(time.Second, "")
	}
	if c.SlowdownFactor() != maxSlowdown {
		t.Fatalf("slowdown must be capped at %v, got %v", maxSlowdown, c.SlowdownFactor())
	}
}

func TestGetAlbumsPageFollowsNext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("offset") == "10" {
			w.Write([]byte(`{"items":[{"id":"b"}],"next":null}`))
			return
		}
		w.Write([]byte(`{"items":[{"id":"a"}],"total":11,"next":"` + webAPIBase + `/artists/x/albums?offset=10&limit=10"}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	albums, next, total, err := c.GetAlbumsPage(context.Background(), ArtistAlbumsFirstPath("x"))
	if err != nil || len(albums) != 1 || next == "" || total != 11 {
		t.Fatalf("first page: %v %v %q total=%d", err, albums, next, total)
	}
	albums, next, _, err = c.GetAlbumsPage(context.Background(), next)
	if err != nil || len(albums) != 1 || albums[0].ID != "b" || next != "" {
		t.Fatalf("last page: %v %v %q", err, albums, next)
	}
}

func newLimitTestClient(t *testing.T, l Limits) (*WebAPIClient, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"id":"x","name":"A"}`))
	}))
	t.Cleanup(srv.Close)
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	if err := c.SetLimits(l); err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

func TestOwnWindowLimitRefusesBackgroundAndLongTapsBeforeSpotifyIsAsked(t *testing.T) {
	c, calls := newLimitTestClient(t, Limits{PerWindow: 3, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500})
	c.SetSpacing(time.Millisecond, time.Millisecond)
	for i := 0; i < 3; i++ {
		if _, err := c.GetArtist(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
	}
	// The window is full for ~30 s: neither a background nor a tap request
	// may reach Spotify, and the error carries the time it frees up.
	for _, ctx := range []context.Context{WithBackground(context.Background()), context.Background()} {
		_, err := c.GetArtist(ctx, "x")
		rl, ok := IsRateLimited(err)
		if !ok || !rl.Local || rl.Reason != "window" || rl.RetryAfter() < 25*time.Second {
			t.Fatalf("expected an own-limit error for the full window, got %v", err)
		}
	}
	if *calls != 3 {
		t.Fatalf("no request beyond the own limit may be sent, got %d calls", *calls)
	}
	if u := c.Usage(); u.Window != 3 || u.Hour != 3 || u.Day != 3 {
		t.Fatalf("usage counters: %+v", u)
	}
	if c.LocalBlockedUntil().IsZero() {
		t.Fatal("LocalBlockedUntil must report the block")
	}
	if !c.BlockedUntil().IsZero() {
		t.Fatal("an own limit must not look like a Spotify 429 block")
	}
	if c.SlowdownFactor() != 1 {
		t.Fatal("an own limit must not slow the client down like a 429 does")
	}
}

func TestOwnHourAndDayLimits(t *testing.T) {
	c, calls := newLimitTestClient(t, Limits{PerWindow: 5, PerHour: 5, PerDay: 6, BackgroundGapMS: 500})
	now := time.Now()
	c.now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		if _, err := c.GetArtist(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(40 * time.Second) // stay clear of the 30 s window
	}
	_, err := c.GetArtist(context.Background(), "x")
	if rl, ok := IsRateLimited(err); !ok || rl.Reason != "hour" {
		t.Fatalf("expected the hour limit, got %v", err)
	}
	now = now.Add(2 * time.Hour) // hour is free again, one request of the day budget is left
	if _, err := c.GetArtist(context.Background(), "x"); err != nil {
		t.Fatalf("the sixth request of the day must pass: %v", err)
	}
	now = now.Add(2 * time.Hour)
	_, err = c.GetArtist(context.Background(), "x")
	if rl, ok := IsRateLimited(err); !ok || rl.Reason != "day" {
		t.Fatalf("expected the day limit, got %v", err)
	}
	now = now.Add(25 * time.Hour)
	if _, err := c.GetArtist(context.Background(), "x"); err != nil {
		t.Fatalf("after 25 h the budget must be free again: %v", err)
	}
	if *calls != 7 {
		t.Fatalf("calls=%d", *calls)
	}
}

func TestShortWindowWaitIsAbsorbedForTaps(t *testing.T) {
	c, calls := newLimitTestClient(t, Limits{PerWindow: 2, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500})
	// Two requests recorded 29 s ago: the window frees in ~1 s -> a tap waits.
	past := time.Now().Add(-29 * time.Second)
	c.RestoreUsage(UsageState{RecentMS: []int64{past.UnixMilli(), past.UnixMilli()}, Hours: map[int64]int{past.Truncate(time.Hour).Unix(): 2}})
	start := time.Now()
	if _, err := c.GetArtist(context.Background(), "x"); err != nil {
		t.Fatalf("a tap that only waits ~1 s must succeed: %v", err)
	}
	if time.Since(start) < 500*time.Millisecond || *calls != 1 {
		t.Fatalf("expected a short wait then one call, waited %s calls=%d", time.Since(start), *calls)
	}
}

func TestUsageIsPersistedAndRestored(t *testing.T) {
	c, _ := newLimitTestClient(t, Limits{PerWindow: 10, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500})
	var saved UsageState
	c.SetUsageHook(func(st UsageState) { saved = st })
	if _, err := c.GetArtist(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if len(saved.RecentMS) != 1 {
		t.Fatalf("the first request must be handed to the persistence hook, got %+v", saved)
	}
	c2, _ := newLimitTestClient(t, Limits{PerWindow: 10, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500})
	c2.RestoreUsage(saved)
	if u := c2.Usage(); u.Window != 1 || u.Hour != 1 || u.Day != 1 {
		t.Fatalf("restored usage: %+v", u)
	}
}

func TestLimitsValidation(t *testing.T) {
	for _, l := range []Limits{
		{PerWindow: 0, PerHour: 10, PerDay: 10, BackgroundGapMS: 1000},
		{PerWindow: 500, PerHour: 600, PerDay: 4000, BackgroundGapMS: 1000},
		{PerWindow: 40, PerHour: 30, PerDay: 4000, BackgroundGapMS: 1000},
		{PerWindow: 40, PerHour: 600, PerDay: 100, BackgroundGapMS: 1000},
		{PerWindow: 40, PerHour: 600, PerDay: 4000, BackgroundGapMS: 10},
	} {
		if l.Validate() == nil {
			t.Fatalf("expected %+v to be rejected", l)
		}
	}
	if err := DefaultLimits().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestIdenticalConcurrentRequestsShareOneCall(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		w.Write([]byte(`{"id":"x","name":"Shared"}`))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	var wg sync.WaitGroup
	names := make([]string, 4)
	for i := range names {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a, err := c.GetArtist(context.Background(), "x")
			if err != nil {
				t.Error(err)
			}
			names[i] = a.Name
		}(i)
	}
	time.Sleep(100 * time.Millisecond) // all four are waiting on the one call
	close(release)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("four identical concurrent requests must cost one call, got %d", calls)
	}
	for _, n := range names {
		if n != "Shared" {
			t.Fatalf("every waiter must get the shared answer: %v", names)
		}
	}
	if u := c.Usage(); u.Hour != 1 {
		t.Fatalf("the shared call must be counted once, got %d", u.Hour)
	}
}

func TestPreloadLeavesWindowHeadroomForTaps(t *testing.T) {
	c := NewWebAPIClient(staticToken)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.limits = Limits{PerWindow: 10, PerHour: 1000, PerDay: 10000, BackgroundGapMS: 500, PreloadGapMS: 1}
	c.SetSpacing(0, 0)
	pre := WithPreload(context.Background())
	for i := 0; i < 7; i++ { // 70 % of 10
		delay, err := c.reserveSlot(modeOf(pre))
		if err != nil || delay > time.Second {
			t.Fatalf("preload request %d must go through quickly, got %v %v", i, delay, err)
		}
	}
	delay, err := c.reserveSlot(modeOf(pre))
	if err != nil || delay < 25*time.Second {
		t.Fatalf("the 8th preload request must wait for the window (headroom for taps), got %v %v", delay, err)
	}
	// ...while a tap is still served straight away from the headroom.
	c.usage.recent = c.usage.recent[:7] // forget the reserved 8th slot
	c.lastRequest, c.lastPreload = now, now
	c.usage.hours = map[int64]int{now.Truncate(time.Hour).Unix(): 7}
	if delay, err := c.reserveSlot(modeTap); err != nil || delay > time.Second {
		t.Fatalf("a tap must still get through: %v %v", delay, err)
	}
}

// A preload or background warm-up that falls back to the Web API stops at
// its share of the day budget; the rest stays for taps.
func TestBackgroundLeavesDayBudgetForTaps(t *testing.T) {
	c := NewWebAPIClient(staticToken)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.limits = Limits{PerWindow: 1000, PerHour: 80, PerDay: 80, BackgroundGapMS: 500, PreloadGapMS: 300}
	c.SetSpacing(0, 0)
	c.usage.hours = map[int64]int{now.Add(-2 * time.Hour).Truncate(time.Hour).Unix(): 48} // 60 % of 80
	for _, ctx := range []context.Context{WithPreload(context.Background()), WithBackground(context.Background())} {
		_, err := c.reserveSlot(modeOf(ctx))
		var rl *RateLimitError
		if !errors.As(err, &rl) || rl.Reason != "day-share" {
			t.Fatalf("%s must stop at its day share, got %v", modeOf(ctx), err)
		}
	}
	if _, err := c.reserveSlot(modeTap); err != nil {
		t.Fatalf("a tap must still use the reserve: %v", err)
	}
}

func TestGetShowAndEpisodes(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Path {
		case "/v1/shows/show1":
			w.Write([]byte(`{"id":"show1","name":"MuPi Podcast","uri":"spotify:show:show1","publisher":"MuPi","images":[{"url":"https://x/show.jpg","width":300}],"total_episodes":3}`))
		case "/v1/shows/show1/episodes":
			if got := r.URL.Query().Get("limit"); got != "50" {
				t.Fatalf("unexpected episode page limit %q", got)
			}
			w.Write([]byte(`{"items":[
				{"id":"e1","name":"Folge 1","uri":"spotify:episode:e1","duration_ms":123000,"release_date":"2026-10-01","is_playable":true,"images":[{"url":"https://x/e1.jpg","width":300}]},
				{"id":"e2","name":"Nicht verfügbar","uri":"spotify:episode:e2","is_playable":false},
				{"id":"e3","name":"Folge 3","uri":"spotify:episode:e3","duration_ms":456000}
			],"next":null}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(0, 0)
	show, err := c.GetShow(context.Background(), "show1")
	if err != nil {
		t.Fatal(err)
	}
	if show.ID != "show1" || show.Name != "MuPi Podcast" || show.Publisher != "MuPi" || show.TotalEpisodes != 3 {
		t.Fatalf("unexpected show: %#v", show)
	}
	episodes, err := c.GetShowEpisodes(context.Background(), "show1")
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 2 || episodes[0].ID != "e1" || episodes[1].ID != "e3" {
		t.Fatalf("expected playable/missing-is_playable episodes only, got %#v", episodes)
	}
	if episodes[0].DurationMS != 123000 || episodes[0].ReleaseDate != "2026-10-01" {
		t.Fatalf("episode metadata lost: %#v", episodes[0])
	}
	if calls != 2 {
		t.Fatalf("expected exactly show + episode requests, got %d", calls)
	}
}

func TestPlaybackDevicesAndTransfer(t *testing.T) {
	var transferCalls int
	var transferBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Fatalf("unexpected Authorization header %q", got)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/me/player/devices":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"devices":[{"id":"dev-1","is_active":false,"is_restricted":false,"name":"KitchenBox","type":"Speaker"}]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/me/player":
			transferCalls++
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			transferBody = string(body)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c := NewWebAPIClientWithBaseURL(staticToken, srv.URL+"/v1")
	c.SetSpacing(0, 0)
	devices, err := c.PlaybackDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != "dev-1" || devices[0].Name != "KitchenBox" {
		t.Fatalf("unexpected devices: %#v", devices)
	}
	if err := c.TransferPlayback(context.Background(), devices[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if transferCalls != 1 {
		t.Fatalf("expected one playback transfer, got %d", transferCalls)
	}
	if transferBody != `{"device_ids":["dev-1"],"play":false}` {
		t.Fatalf("unexpected transfer body %q", transferBody)
	}
}

func TestReadSpotifyBodyRejectsOversizedResponse(t *testing.T) {
	ok := strings.Repeat("a", maxSpotifyResponseBytes)
	if data, err := readSpotifyBody(strings.NewReader(ok)); err != nil || len(data) != maxSpotifyResponseBytes {
		t.Fatalf("response at the limit must be read whole, got %d bytes, err %v", len(data), err)
	}
	if _, err := readSpotifyBody(strings.NewReader(ok + "a")); err == nil {
		t.Fatal("response above the limit must be rejected, not truncated")
	}
}

// Account-bound requests use the account token, playlists try it first,
// everything else the catalog token; catalog paths get the market.
func TestTokenRoutingAndMarket(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Authorization") + " " + r.URL.Query().Get("market")
		mu.Unlock()
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := NewWebAPIClientWithBaseURL(func(context.Context) (string, error) { return "app", nil }, srv.URL)
	c.SetSpacing(0, 0)
	c.SetMarket("de")
	userOK := true
	c.SetUserTokenSource(func(context.Context) (string, error) {
		if !userOK {
			return "", errors.New("authorization ended")
		}
		return "user", nil
	})
	for _, path := range []string{"/albums/a1/tracks?limit=50", "/artists/x1", "/me/player/devices", "/playlists/p1/items?limit=50"} {
		if _, err := c.getWithRetry(context.Background(), path, false); err != nil {
			t.Fatal(err)
		}
	}
	userOK = false
	if _, err := c.getWithRetry(context.Background(), "/playlists/p2/items?limit=50", false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"/albums/a1/tracks":   "Bearer app DE",
		"/artists/x1":         "Bearer app ",
		"/me/player/devices":  "Bearer user ",
		"/playlists/p1/items": "Bearer user DE",
		"/playlists/p2/items": "Bearer app DE",
	}
	mu.Lock()
	defer mu.Unlock()
	for path, w := range want {
		if seen[path] != w {
			t.Errorf("%s: %q, want %q", path, seen[path], w)
		}
	}
}

// The day count is split by cause and survives a restart.
func TestUsageCountsByCause(t *testing.T) {
	c := NewWebAPIClient(staticToken)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.limits = Limits{PerWindow: 1000, PerHour: 1000, PerDay: 5000, BackgroundGapMS: 500, PreloadGapMS: 300}
	c.SetSpacing(0, 0)
	for _, mode := range []requestMode{modeTap, modeTap, modeBackground, modePreload} {
		if _, err := c.reserveSlot(mode); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]int{"tap": 2, "background": 1, "preload": 1}
	if got := c.Usage().DayByCause; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("by cause %v, want %v", got, want)
	}
	c2 := NewWebAPIClient(staticToken)
	c2.now = c.now
	c2.RestoreUsage(c.usage.state())
	if got := c2.Usage().DayByCause; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after restore %v, want %v", got, want)
	}
}
