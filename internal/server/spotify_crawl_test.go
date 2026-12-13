package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

// fakeSpotifyCatalog imitates the Web API's artist-albums endpoint including
// a rolling-window quota, so tests can prove the box stays below it.
type fakeSpotifyCatalog struct {
	mu        sync.Mutex
	albums    map[string]int // artist id -> album count
	window    time.Duration
	quota     int
	stamps    []time.Time
	requests  int
	limited   int
	hits      map[string]int // "artist@offset" -> successful responses
	limitAt   string         // "artist@offset": answer 429 (Retry-After 3600) exactly once
	limitDone bool
	failWith  int         // non-zero: answer every request with this HTTP status
	at        []time.Time // when each request arrived (pace checks)
}

func (f *fakeSpotifyCatalog) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /artists/{id}/albums", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		f.at = append(f.at, time.Now())
		if f.failWith != 0 {
			w.WriteHeader(f.failWith)
			return
		}
		id := r.PathValue("id")
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		now := time.Now()
		kept := f.stamps[:0]
		for _, at := range f.stamps {
			if now.Sub(at) < f.window {
				kept = append(kept, at)
			}
		}
		f.stamps = append(kept, now)
		key := fmt.Sprintf("%s@%d", id, offset)
		if len(f.stamps) > f.quota || (f.limitAt == key && !f.limitDone) {
			if f.limitAt == key {
				f.limitDone = true
			}
			f.limited++
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		f.hits[key]++
		total := f.albums[id]
		var items []string
		for i := offset; i < offset+10 && i < total; i++ {
			items = append(items, fmt.Sprintf(`{"id":"%s-%d","name":"Folge %d","release_date":"%d-01-01","album_type":"album"}`, id, i, i, 2000+(total-i)%25))
		}
		next := "null"
		if offset+10 < total {
			next = fmt.Sprintf(`"http://%s/artists/%s/albums?include_groups=album,single&limit=10&offset=%d"`, r.Host, id, offset+10)
		}
		w.Write([]byte(fmt.Sprintf(`{"items":[%s],"total":%d,"next":%s}`, strings.Join(items, ","), total, next)))
	})
	return mux
}

func newCrawlTestAPI(t *testing.T, f *fakeSpotifyCatalog) *API {
	t.Helper()
	api, _ := spotifyContentTestAPI(t, f.mux())
	// The production budget is per 30 s; these tests run the same traffic in
	// a few seconds, so the own limits are raised out of the way here (they
	// have their own tests).
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api.SpotifyWebAPI.SetSpacing(15*time.Millisecond, 45*time.Millisecond)
	api.CrawlTuning = &crawlTuning{IdleAfter: 0, Poll: 5 * time.Millisecond}
	t.Cleanup(api.Shutdown)
	return api
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The scenario from the field: four big series added in one go must be
// crawled completely without ever hitting the quota (Spotify: rolling
// window, per app).
func TestBulkArtistImportStaysUnderQuotaAndCompletes(t *testing.T) {
	f := &fakeSpotifyCatalog{
		albums: map[string]int{"ninjago": 215, "dreifragezeichen": 220, "kids": 96, "playmobil": 101},
		window: time.Second, quota: 30, hits: map[string]int{},
	}
	api := newCrawlTestAPI(t, f)
	for id := range f.albums {
		api.enqueueCrawl(id, false)
	}
	waitFor(t, "all four crawls to complete", 20*time.Second, func() bool {
		for id := range f.albums {
			if _, complete, _ := api.crawlProgress(id); !complete {
				return false
			}
		}
		return true
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limited != 0 {
		t.Fatalf("the crawl hit the quota %d times", f.limited)
	}
	for id, total := range f.albums {
		loaded, complete, _ := api.crawlProgress(id)
		if !complete || loaded != total {
			t.Fatalf("%s: loaded %d of %d (complete=%v)", id, loaded, total, complete)
		}
	}
	if want := 22 + 22 + 10 + 11; f.requests != want {
		t.Fatalf("expected exactly %d requests (one per page), got %d", want, f.requests)
	}
}

// A 429 in the middle of a big list must keep the pages already loaded and
// continue at the saved page after the block -- not start over.
func TestCrawlKeepsProgressAndResumesAtSavedPage(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"big": 120}, window: time.Second, quota: 1000, hits: map[string]int{}, limitAt: "big@50"}
	api := newCrawlTestAPI(t, f)
	api.enqueueCrawl("big", false)
	waitFor(t, "the rate limit to hit", 10*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.limited == 1
	})
	waitFor(t, "progress to be saved", 5*time.Second, func() bool {
		loaded, _, _ := api.crawlProgress("big")
		return loaded == 50
	})
	st, _ := api.loadCrawl("big")
	if st.Complete || !strings.Contains(st.Next, "offset=50") {
		t.Fatalf("progress must point at the failed page, got next=%q complete=%v", st.Next, st.Complete)
	}

	// "Reboot": a fresh API + client on the same database, block gone.
	api2, _ := spotifyContentTestAPI(t, f.mux())
	api2.Store.Close()
	api2.Store = api.Store
	if err := api2.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api2.SpotifyWebAPI.SetSpacing(15*time.Millisecond, 45*time.Millisecond)
	api2.CrawlTuning = api.CrawlTuning
	t.Cleanup(api2.Shutdown)
	api2.enqueueCrawl("big", false)
	waitFor(t, "the resumed crawl to complete", 10*time.Second, func() bool {
		_, complete, _ := api2.crawlProgress("big")
		return complete
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hits["big@0"] != 1 || f.hits["big@40"] != 1 {
		t.Fatalf("pages before the limit must not be fetched again: %v", f.hits)
	}
	if loaded, _, _ := api2.crawlProgress("big"); loaded != 120 {
		t.Fatalf("expected all 120 albums, got %d", loaded)
	}
}

// Opening an artist waits for the first chunk only and returns quickly with
// complete=false; the remainder is left to the background crawl.
func TestArtistOpenReturnsFirstChunkOnly(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"big": 220}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond} // keep the background crawl out of this test
	api.touchSpotifyUse()                                                            // the tap itself (the HTTP handler does this)
	resp, err := api.spotifyChildren(context.Background(), spotify.ResourceArtist, "big")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 220 {
		t.Fatalf("Spotify's album total must be passed on for the \"N of Total\" display, got %d", resp.Total)
	}
	if len(resp.Items) != artistFirstChunk || resp.Complete {
		t.Fatalf("expected the first %d albums and complete=false, got %d complete=%v", artistFirstChunk, len(resp.Items), resp.Complete)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.requests != artistFirstChunk/10 {
		t.Fatalf("opening must cost %d requests, got %d", artistFirstChunk/10, f.requests)
	}
}

// An artist whose full list was cached by the older single-blob cache must be
// served without any request.
func TestArtistOpenMigratesOldAlbumCache(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	old, _ := json.Marshal([]spotify.CatalogAlbum{{ID: "a1", Name: "Alt 1", ReleaseDate: "2020-01-01"}, {ID: "a2", Name: "Alt 2", ReleaseDate: "2021-01-01"}})
	if err := api.Store.SetSpotifyCache("artist-albums", "old", string(old), time.Hour); err != nil {
		t.Fatal(err)
	}
	resp, err := api.spotifyChildren(context.Background(), spotify.ResourceArtist, "old")
	if err != nil || len(resp.Items) != 2 || !resp.Complete {
		t.Fatalf("expected the two cached albums, complete: %v %#v", err, resp)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.requests != 0 {
		t.Fatalf("a cached artist must not cost requests, got %d", f.requests)
	}
}

// A due refresh looks at the newest page only and adds what is new.
func TestRefreshPrependsNewAlbumsWithOneRequest(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"s": 12}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	// The stored list is the fake's list minus its newest two albums.
	full := 12
	var known []spotify.CatalogAlbum
	for i := 2; i < full; i++ {
		known = append(known, spotify.CatalogAlbum{ID: fmt.Sprintf("s-%d", i), Name: fmt.Sprintf("Folge %d", i), ReleaseDate: fmt.Sprintf("%d-01-01", 2000+(full-i)%25)})
	}
	api.saveCrawl("s", artistCrawl{Albums: known, Complete: true, CheckedAt: time.Now().Add(-30 * 24 * time.Hour)})
	done, err := api.crawlStep(context.Background(), "s")
	if err != nil || !done {
		t.Fatalf("refresh: done=%v err=%v", done, err)
	}
	st, _ := api.loadCrawl("s")
	if len(st.Albums) != 12 || st.Albums[0].ID != "s-0" || st.refreshDue(artistRefreshEvery) {
		t.Fatalf("expected 12 albums, newest first, fresh check; got %d first=%s due=%v", len(st.Albums), st.Albums[0].ID, st.refreshDue(artistRefreshEvery))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.requests != 1 {
		t.Fatalf("a refresh must cost one request here, got %d", f.requests)
	}
}

// Nothing below an added artist is fetched until somebody opens it: adding
// (and booting) costs zero requests; only opening loads the first chunk.
func TestNoRequestsUntilALevelIsOpened(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"a": 60}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: 0, Poll: 5 * time.Millisecond}
	if _, err := api.Store.InsertSpotifyContentItem(storeArtistItem("a")); err != nil {
		t.Fatal(err)
	}
	api.ResumeSpotifyCrawls() // boot: only interrupted crawls of opened artists resume
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	n := f.requests
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("an added but never opened artist must cost no requests, got %d", n)
	}
}

// When the own budget is used up, opening an artist answers 429 with
// Retry-After without asking Spotify, and the admin view names the block.
func TestOwnBudgetExhaustedStopsSpotifyRequestsAndIsVisible(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"a": 60}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 2, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	h := api.Handler()
	// Two requests are allowed, the third must be refused locally.
	w := ttsRequest(t, h, http.MethodGet, "/api/spotify/content/artist/a/children", "")
	if w.Code != http.StatusOK && w.Code != http.StatusTooManyRequests {
		t.Fatalf("unexpected status %d %s", w.Code, w.Body.String())
	}
	w = ttsRequest(t, h, http.MethodGet, "/api/spotify/content/artist/b/children", "")
	if w.Code != http.StatusOK {
		t.Fatalf("second one-page artist must succeed: %d %s", w.Code, w.Body.String())
	}
	w = ttsRequest(t, h, http.MethodGet, "/api/spotify/content/artist/c/children", "")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 + Retry-After from the own limit, got %d %s", w.Code, w.Body.String())
	}
	f.mu.Lock()
	requests := f.requests
	f.mu.Unlock()
	if requests > 2 {
		t.Fatalf("Spotify must not be asked beyond the own limit, got %d requests", requests)
	}
	w = ttsRequest(t, h, http.MethodGet, "/api/admin/spotify/limits", "")
	var view spotifyLimitsResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil {
		t.Fatalf("limits view: %d %s", w.Code, w.Body.String())
	}
	if view.LocalBlockedUntil == "" || view.SpotifyBlockedUntil != "" || view.Usage.Window != 2 || view.Limits.PerWindow != 2 {
		t.Fatalf("admin view must show the own block and the counters: %+v", view)
	}
}

func TestAdminCanChangeAndPersistLimits(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	h := api.Handler()
	w := ttsRequest(t, h, http.MethodPut, "/api/admin/spotify/limits", `{"per_window":20,"per_hour":300,"per_day":2000,"background_gap_ms":8000}`)
	if w.Code != 200 {
		t.Fatalf("PUT limits: %d %s", w.Code, w.Body.String())
	}
	if l := api.SpotifyWebAPI.Limits(); l.PerWindow != 20 || l.BackgroundGapMS != 8000 {
		t.Fatalf("limits not applied: %+v", l)
	}
	if w := ttsRequest(t, h, http.MethodPut, "/api/admin/spotify/limits", `{"per_window":0,"per_hour":300,"per_day":2000,"background_gap_ms":8000}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid limits must be rejected, got %d", w.Code)
	}
	// "Restart": a new client on the same store gets the stored limits back.
	api2, _ := spotifyContentTestAPI(t, f.mux())
	api2.Store.Close()
	api2.Store = api.Store
	api2.WireSpotifyLimits()
	t.Cleanup(api2.Shutdown)
	if l := api2.SpotifyWebAPI.Limits(); l.PerWindow != 20 || l.PerHour != 300 {
		t.Fatalf("stored limits must be restored at start: %+v", l)
	}
}

// The old default (10 / 60 / 80) stored on a box is replaced by the current
// default at start; limits lowered after a real lockout are kept.
func TestStoredOldDefaultLimitsGiveWayToTheNewDayBudget(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	for _, tc := range []struct {
		stored  string
		wantDay int
	}{
		{`{"per_window":10,"per_hour":60,"per_day":80,"background_gap_ms":6000,"preload_gap_ms":3000}`, spotify.DefaultLimits().PerDay},
		{`{"per_window":6,"per_hour":36,"per_day":60,"background_gap_ms":6000,"preload_gap_ms":3000}`, 60},
	} {
		api, _ := spotifyContentTestAPI(t, f.mux())
		if err := api.Store.SetSpotifyCache(limitsCacheType, limitsCacheID, tc.stored, crawlStateTTL); err != nil {
			t.Fatal(err)
		}
		api.WireSpotifyLimits()
		t.Cleanup(api.Shutdown)
		if l := api.SpotifyWebAPI.Limits(); l.PerDay != tc.wantDay {
			t.Fatalf("stored %s: day budget %d, want %d", tc.stored, l.PerDay, tc.wantDay)
		}
	}
	if spotify.DefaultLimits().PerDay != 300 {
		t.Fatalf("default day budget %d", spotify.DefaultLimits().PerDay)
	}
}

func storeArtistItem(id string) store.SpotifyContentItem {
	return store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "artist", ProviderID: id, ProviderURI: "spotify:artist:" + id, ProviderName: id, DisplayName: id}
}

// Reboot: the own request history, the limits and a Spotify 429 window all
// come back from the database; nothing may be asked right after the restart
// that the box would not have been allowed to ask before it.
func TestLimitsUsageAndBlockSurviveReboot(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"a": 60}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	api.WireSpotifyLimits()
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 3, PerHour: 100, PerDay: 1000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/spotify/limits", `{"per_window":3,"per_hour":100,"per_day":1000,"background_gap_ms":500}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	for i := 0; i < 3; i++ {
		if _, _, _, err := api.SpotifyWebAPI.GetAlbumsPage(context.Background(), spotify.ArtistAlbumsFirstPath("a")); err != nil {
			t.Fatal(err)
		}
	}
	api.SpotifyWebAPI.RestoreBlock(time.Now().Add(2 * time.Hour)) // pretend a 429 happened
	api.FlushSpotifyUsage()                                       // what shutdown does

	// A hard stop right after a 429 must not lose the window either: the hook
	// persists it itself.
	api.SpotifyWebAPI.SetRateLimitHook(nil)
	api.WireSpotifyLimits() // re-install the hooks
	until := time.Now().Add(3 * time.Hour)
	api.Store.SetSpotifyCache(limitsCacheType, blockCacheID, until.UTC().Format(time.RFC3339Nano), 4*time.Hour)

	api2, _ := spotifyContentTestAPI(t, f.mux())
	api2.Store.Close()
	api2.Store = api.Store
	api2.WireSpotifyLimits()
	t.Cleanup(api2.Shutdown)
	if l := api2.SpotifyWebAPI.Limits(); l.PerWindow != 3 {
		t.Fatalf("limits lost on reboot: %+v", l)
	}
	if u := api2.SpotifyWebAPI.Usage(); u.Window != 3 || u.Hour != 3 || u.Day != 3 {
		t.Fatalf("request history lost on reboot: %+v", u)
	}
	blocked := api2.SpotifyWebAPI.BlockedUntil()
	if blocked.Before(time.Now().Add(2*time.Hour + 30*time.Minute)) {
		t.Fatalf("the Spotify 429 window must be restored, got %v", blocked)
	}
	before := func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.requests }
	n := before()
	if _, _, _, err := api2.SpotifyWebAPI.GetAlbumsPage(context.Background(), spotify.ArtistAlbumsFirstPath("a")); err == nil {
		t.Fatal("no request may pass right after the reboot")
	}
	if before() != n {
		t.Fatal("Spotify was asked although the restored block is still open")
	}
}

// An upgrade from the version that stored the 429 window under its old key
// must not forget an open window.
func TestLegacyRateLimitWindowIsStillRestored(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api, _ := spotifyContentTestAPI(t, f.mux())
	until := time.Now().Add(5 * time.Hour)
	if err := api.Store.SetSpotifyCache(limitsCacheType, legacyBlockCacheID, until.UTC().Format(time.RFC3339Nano), 6*time.Hour); err != nil {
		t.Fatal(err)
	}
	api.WireSpotifyLimits()
	if api.SpotifyWebAPI.BlockedUntil().Before(time.Now().Add(4 * time.Hour)) {
		t.Fatal("the legacy 429 window must be restored")
	}
}

// A cache entry past its TTL is served at once; the refresh happens in the
// background and is requested only once however often the entry is used.
func TestStaleCacheIsServedAtOnceAndRefreshedInBackground(t *testing.T) {
	var mu sync.Mutex
	tracksCalls := 0
	// Hold the simulated network response until all stale reads have completed.
	// Otherwise a fast refresh may legitimately replace the cache between reads.
	refreshReady := make(chan struct{})
	var refreshOnce sync.Once
	allowRefresh := func() { refreshOnce.Do(func() { close(refreshReady) }) }
	defer allowRefresh()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /albums/{id}/tracks", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tracksCalls++
		mu.Unlock()
		select {
		case <-refreshReady:
		case <-r.Context().Done():
			return
		}
		w.Write([]byte(`{"items":[{"id":"t-new","name":"Neu","uri":"spotify:track:t-new"}],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	api.CrawlTuning = &crawlTuning{IdleAfter: 0, Poll: 5 * time.Millisecond}
	t.Cleanup(api.Shutdown)
	old, _ := json.Marshal([]spotify.CatalogTrack{{ID: "t-old", Name: "Alt", URI: "spotify:track:t-old"}})
	// ttl -1s: stored as already expired (stale)
	if err := api.Store.SetSpotifyCache("album-tracks", "alb", string(old), -time.Second); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		resp, err := api.spotifyChildren(context.Background(), spotify.ResourceAlbum, "alb")
		if err != nil || len(resp.Items) != 1 || resp.Items[0].ProviderID != "t-old" {
			t.Fatalf("a stale entry must be served immediately, got %v %#v", err, resp.Items)
		}
	}
	allowRefresh()
	waitFor(t, "the background refresh", 5*time.Second, func() bool {
		raw, _, stale, _ := api.Store.GetSpotifyCache("album-tracks", "alb")
		return !stale && strings.Contains(raw, "t-new")
	})
	mu.Lock()
	defer mu.Unlock()
	if tracksCalls != 1 {
		t.Fatalf("three uses of one stale entry must cause exactly one refresh request, got %d", tracksCalls)
	}
}

func testBoxSettings() store.BoxSettings {
	return store.BoxSettings{Language: "de", AdminLanguage: "de", TTS: store.TTSSettings{Language: "de", BackgroundCPUPercent: 30}, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}
}

// Spotify's limit belongs to the app (client id): a new client id must not
// inherit the old app's block, counters or slowdown -- but the same id after
// a restart must.
func TestNewClientIDStartsWithoutTheOldAppsBlock(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api, _ := spotifyContentTestAPI(t, f.mux())
	t.Cleanup(api.Shutdown)
	if _, err := api.Store.EnsureBoxSettings(testBoxSettings()); err != nil {
		t.Fatal(err)
	}
	api.WireSpotifyLimits()
	until := time.Now().Add(20 * time.Hour)
	api.SpotifyWebAPI.RestoreBlock(until)
	api.Store.SetSpotifyCache(limitsCacheType, blockCacheID, until.UTC().Format(time.RFC3339Nano), 21*time.Hour)

	// Same app after a "reboot": the block is kept.
	same, _ := spotifyContentTestAPI(t, f.mux())
	same.Store.Close()
	same.Store = api.Store
	same.WireSpotifyLimits()
	t.Cleanup(same.Shutdown)
	if same.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatal("the same client id must keep its block across a restart")
	}

	// Entering another client id in the admin drops the old app's state.
	session := adminSessionForTest(t, api.Handler())
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/spotify/client-id", `{"client_id":"a-completely-new-app"}`, session)
	if w.Code != 200 {
		t.Fatalf("PUT client-id: %d %s", w.Code, w.Body.String())
	}
	if !api.SpotifyWebAPI.BlockedUntil().IsZero() || api.SpotifyWebAPI.SlowdownFactor() != 1 {
		t.Fatal("a new client id must start without the old block")
	}
	// ...and it stays gone after a restart with the new id.
	next, _ := spotifyContentTestAPI(t, f.mux())
	next.Store.Close()
	next.Store = api.Store
	next.SpotifyAuth.SetClientID("a-completely-new-app")
	next.WireSpotifyLimits()
	t.Cleanup(next.Shutdown)
	if !next.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatal("the dropped block must not come back at the next start")
	}
	// A restart with yet another id also starts clean.
	other, _ := spotifyContentTestAPI(t, f.mux())
	other.Store.Close()
	other.Store = api.Store
	other.SpotifyAuth.SetClientID("third-app")
	other.SpotifyWebAPI.RestoreBlock(time.Time{})
	other.WireSpotifyLimits()
	t.Cleanup(other.Shutdown)
	if !other.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatal("a different client id at start must not inherit a block")
	}
}

func TestAdminCanReleaseABlockManually(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api, _ := spotifyContentTestAPI(t, f.mux())
	t.Cleanup(api.Shutdown)
	api.WireSpotifyLimits()
	api.SpotifyWebAPI.RestoreBlock(time.Now().Add(10 * time.Hour))
	api.Store.SetSpotifyCache(limitsCacheType, blockCacheID, time.Now().Add(10*time.Hour).UTC().Format(time.RFC3339Nano), 11*time.Hour)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/limits/reset-block", `{}`)
	if w.Code != 200 || !api.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	again, _ := spotifyContentTestAPI(t, f.mux())
	again.Store.Close()
	again.Store = api.Store
	again.WireSpotifyLimits()
	t.Cleanup(again.Shutdown)
	if !again.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatal("a released block must stay released after a restart")
	}
}

// ---- manual preload

func (f *fakeSpotifyCatalog) withTracks(mux *http.ServeMux, calls *int, mu *sync.Mutex) {
	mux.HandleFunc("GET /albums/{id}/tracks", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls++
		mu.Unlock()
		w.Write([]byte(`{"items":[{"id":"t-` + r.PathValue("id") + `","name":"Kapitel 1","uri":"spotify:track:t-` + r.PathValue("id") + `"}],"next":null}`))
	})
}

func newPreloadTestAPI(t *testing.T, f *fakeSpotifyCatalog, trackCalls *int, mu *sync.Mutex) *API {
	t.Helper()
	mux := f.mux()
	f.withTracks(mux, trackCalls, mu)
	api, _ := spotifyContentTestAPI(t, mux)
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api.SpotifyWebAPI.SetSpacing(5*time.Millisecond, 20*time.Millisecond)
	api.SpotifyWebAPI.SetPreloadGap(10 * time.Millisecond)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	t.Cleanup(api.Shutdown)
	for _, id := range []string{"ninjago", "kids", "small"} {
		if _, err := api.Store.InsertSpotifyContentItem(storeArtistItem(id)); err != nil {
			t.Fatal(err)
		}
	}
	return api
}

func waitPreload(t *testing.T, api *API) preloadState {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if st := api.preload.snapshot(); !st.Running && st.Phase != "" {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("preload did not finish")
	return preloadState{}
}

func TestPreloadAlbumsLoadsEveryAddedArtistWithoutHittingTheQuota(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"ninjago": 215, "kids": 96, "small": 30}, window: time.Second, quota: 60, hits: map[string]int{}}
	var mu sync.Mutex
	calls := 0
	api := newPreloadTestAPI(t, f, &calls, &mu)
	st, err := api.StartSpotifyPreload("albums")
	if err != nil || st.EstimatedRequests < 15 {
		t.Fatalf("start: %v %+v", err, st)
	}
	if _, err := api.StartSpotifyPreload("albums"); !errors.Is(err, errPreloadRunning) {
		t.Fatalf("a second start must be refused, got %v", err)
	}
	st = waitPreload(t, api)
	if st.Phase != "done" || st.ArtistsDone != 3 || st.AlbumsLoaded != 215+96+30 || st.Errors != 0 {
		t.Fatalf("preload result: %+v", st)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limited != 0 {
		t.Fatalf("the preload hit the quota %d times", f.limited)
	}
	if want := 22 + 10 + 3; f.requests != want || st.Requests != want {
		t.Fatalf("expected %d page requests, server saw %d, job counted %d", want, f.requests, st.Requests)
	}
}

func TestPreloadTracksLevelFetchesEveryUncachedAlbumOnce(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"ninjago": 25, "kids": 12, "small": 3}, window: time.Second, quota: 1000, hits: map[string]int{}}
	var mu sync.Mutex
	calls := 0
	api := newPreloadTestAPI(t, f, &calls, &mu)
	// One album is cached already: it must not be fetched again.
	pre, _ := json.Marshal([]spotify.CatalogTrack{{ID: "x", Name: "schon da", URI: "spotify:track:x"}})
	api.Store.SetSpotifyCache("album-tracks", "ninjago-0", string(pre), time.Hour)
	if _, err := api.StartSpotifyPreload("tracks"); err != nil {
		t.Fatal(err)
	}
	st := waitPreload(t, api)
	if st.Phase != "done" || st.TracksTotal != 25+12+3-1 || st.TracksDone != st.TracksTotal {
		t.Fatalf("tracks level: %+v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 39 {
		t.Fatalf("expected 39 album track requests, got %d", calls)
	}
	if !api.hasCached("album-tracks", "kids-11") {
		t.Fatal("track lists must be cached for later taps")
	}
}

// The preload's share of the own hour budget ends it with an explanation (the
// rest stays for taps); the progress stays saved and a later preload
// continues instead of starting over.
func TestPreloadStopsAtHourBudgetAndResumesLater(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"ninjago": 215, "kids": 96, "small": 30}, window: time.Second, quota: 1000, hits: map[string]int{}}
	var mu sync.Mutex
	calls := 0
	api := newPreloadTestAPI(t, f, &calls, &mu)
	api.SpotifyWebAPI.SetLimitsUnchecked(spotify.Limits{PerWindow: 100, PerHour: 20, PerDay: 5000, BackgroundGapMS: 500})
	api.SpotifyWebAPI.SetPreloadGap(10 * time.Millisecond)
	if _, err := api.StartSpotifyPreload("albums"); err != nil {
		t.Fatal(err)
	}
	st := waitPreload(t, api)
	if st.Phase != "stopped" || !strings.Contains(st.Message, "Stunden-Limit") {
		t.Fatalf("expected a stop at the hour budget, got %+v", st)
	}
	f.mu.Lock()
	first := f.requests
	f.mu.Unlock()
	if first != 5 {
		t.Fatalf("the preload share (25 %%) of the budget of 20 must be used up exactly, got %d requests", first)
	}
	// Budget raised: continue; the 5 pages already loaded are not fetched again.
	if err := api.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api.SpotifyWebAPI.SetPreloadGap(10 * time.Millisecond)
	api.SpotifyWebAPI.ClearBlock() // fresh counters for this test's raised budget
	if _, err := api.StartSpotifyPreload("albums"); err != nil {
		t.Fatal(err)
	}
	st = waitPreload(t, api)
	f.mu.Lock()
	defer f.mu.Unlock()
	if st.Phase != "done" || st.AlbumsLoaded != 215+96+30 {
		t.Fatalf("second run: %+v", st)
	}
	if want := 22 + 10 + 3; f.requests != want {
		t.Fatalf("resuming must not refetch loaded pages: %d requests, want %d", f.requests, want)
	}
}

func TestPreloadCanBeCancelled(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"ninjago": 215, "kids": 96, "small": 30}, window: time.Second, quota: 1000, hits: map[string]int{}}
	var mu sync.Mutex
	calls := 0
	api := newPreloadTestAPI(t, f, &calls, &mu)
	api.SpotifyWebAPI.SetPreloadGap(80 * time.Millisecond)
	if _, err := api.StartSpotifyPreload("albums"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	api.CancelSpotifyPreload()
	st := waitPreload(t, api)
	if st.Phase != "stopped" || st.Running {
		t.Fatalf("cancel: %+v", st)
	}
	if st.ArtistsDone == 3 {
		t.Fatal("cancel came too late for this test to mean anything")
	}
}

// Spotify's real quota is undocumented, so a 429 teaches the box: it records
// how much it had sent and lowers its own limits below that point.
func TestSpotify429LowersOwnLimitsAndIsRemembered(t *testing.T) {
	requests := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /artists/{id}/albums", func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests > 40 {
			w.Header().Set("Retry-After", "86400")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"items":[],"next":null,"total":0}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	t.Cleanup(api.Shutdown)
	api.WireSpotifyLimits()
	api.SpotifyWebAPI.SetLimitsUnchecked(spotify.Limits{PerWindow: 100, PerHour: 1000, PerDay: 5000, BackgroundGapMS: 500, PreloadGapMS: 300})
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	var last error
	for i := 0; i < 60; i++ {
		if _, _, _, last = api.SpotifyWebAPI.GetAlbumsPage(context.Background(), spotify.ArtistAlbumsFirstPath("a")); last != nil {
			break
		}
	}
	if _, limited := spotify.IsRateLimited(last); !limited {
		t.Fatalf("expected the 429 to surface, got %v", last)
	}
	l := api.SpotifyWebAPI.Limits()
	if l.PerWindow != 24 || l.PerHour != 24 || l.PerDay != 60 {
		t.Fatalf("limits must drop to 60%% of the 40 requests that were sent (window 24, hour 24, day floor 60): %+v", l)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/limits", "")
	var view spotifyLimitsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.LastLimit == nil || view.LastLimit.Hour != 40 {
		t.Fatalf("the admin view must show what the 429 happened after: %v %+v", err, view.LastLimit)
	}
	// Reboot: lowered limits and the event survive.
	again, _ := spotifyContentTestAPI(t, mux)
	again.Store.Close()
	again.Store = api.Store
	again.WireSpotifyLimits()
	t.Cleanup(again.Shutdown)
	if l2 := again.SpotifyWebAPI.Limits(); l2.PerWindow != 24 {
		t.Fatalf("lowered limits must survive a restart: %+v", l2)
	}
}

// Since July 2026 Spotify labels the developer-account quota in the 429 body.
// The box reads it, shows it, remembers it across a restart, and does not let
// a new client id (same developer account) release such a lockout.
func TestQuotaReasonIsReadPersistedAndSurvivesClientIDChange(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /artists/{id}/albums", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "86400")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"status":429,"message":"Too many requests","reason":"QUOTA_EXCEEDED"}}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	t.Cleanup(api.Shutdown)
	if _, err := api.Store.EnsureBoxSettings(testBoxSettings()); err != nil {
		t.Fatal(err)
	}
	api.WireSpotifyLimits()
	_, _, _, err := api.SpotifyWebAPI.GetAlbumsPage(context.Background(), spotify.ArtistAlbumsFirstPath("a"))
	rl, ok := spotify.IsRateLimited(err)
	if !ok || rl.SpotifyReason != "QUOTA_EXCEEDED" || !strings.Contains(err.Error(), "QUOTA_EXCEEDED") {
		t.Fatalf("the reason must be read from the 429 body: %v", err)
	}
	session := adminSessionForTest(t, api.Handler())
	var view spotifyLimitsResponse
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/limits", "", session)
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || view.SpotifyBlockReason != "QUOTA_EXCEEDED" || view.LastLimit == nil || view.LastLimit.Reason != "QUOTA_EXCEEDED" {
		t.Fatalf("the admin view must show the reason: %s", w.Body.String())
	}
	// A new client id under the same developer account keeps the lockout.
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/spotify/client-id", `{"client_id":"another-app-same-account"}`, session); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if api.SpotifyWebAPI.BlockedUntil().IsZero() {
		t.Fatal("a QUOTA_EXCEEDED lockout must survive a client id change (the quota is per developer account)")
	}
	// ...also across a restart with yet another id.
	again, _ := spotifyContentTestAPI(t, mux)
	again.Store.Close()
	again.Store = api.Store
	again.SpotifyAuth.SetClientID("third-app")
	again.WireSpotifyLimits()
	t.Cleanup(again.Shutdown)
	if again.SpotifyWebAPI.BlockedUntil().IsZero() || again.SpotifyWebAPI.BlockReason() != "QUOTA_EXCEEDED" {
		t.Fatalf("lockout and reason must be restored: until=%v reason=%q", again.SpotifyWebAPI.BlockedUntil(), again.SpotifyWebAPI.BlockReason())
	}
}
