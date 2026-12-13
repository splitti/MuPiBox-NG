package server

// Series sync (audit FINDING-006/-007): opened Spotify series complete
// themselves in the background, paced, resumable and refreshed.

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

func seriesSyncAPI(t *testing.T, f *fakeSpotifyCatalog, tuning crawlTuning) *API {
	t.Helper()
	api := newCrawlTestAPI(t, f)
	if tuning.Poll == 0 {
		tuning.Poll = 5 * time.Millisecond
	}
	api.CrawlTuning = &tuning
	return api
}

func (f *fakeSpotifyCatalog) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func openArtist(t *testing.T, api *API, id string) spotifyChildrenResponse {
	t.Helper()
	resp, err := api.spotifyChildren(context.Background(), spotify.ResourceArtist, id)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// Series of 20, 100 and 500 albums complete after a single open, with
// exactly one request per page (nothing fetched twice).
func TestSeriesSyncCompletesOpenedSeries(t *testing.T) {
	for _, total := range []int{20, 100, 500} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			id := fmt.Sprintf("series%d", total)
			f := &fakeSpotifyCatalog{albums: map[string]int{id: total}, window: time.Second, quota: 1000, hits: map[string]int{}}
			api := seriesSyncAPI(t, f, crawlTuning{})
			first := openArtist(t, api, id)
			if len(first.Items) < artistFirstChunk || (total > artistFirstChunk && len(first.Items) == total) {
				t.Fatalf("open must show the first page at once and leave the rest to the sync: %d items", len(first.Items))
			}
			waitFor(t, "the series to complete", 30*time.Second, func() bool {
				_, complete, _ := api.crawlProgress(id)
				return complete
			})
			loaded, _, _ := api.crawlProgress(id)
			if loaded != total {
				t.Fatalf("loaded %d of %d", loaded, total)
			}
			if got, want := f.requestCount(), (total+9)/10; got != want {
				t.Fatalf("%d requests for %d pages", got, want)
			}
			for key, n := range f.hits {
				if n != 1 {
					t.Fatalf("page %s fetched %d times", key, n)
				}
			}
		})
	}
}

// At most one background page per Pace across all series, and while the
// touch UI is in use the sync waits.
func TestSeriesSyncKeepsItsPace(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"a": 100, "b": 100}, window: time.Second, quota: 1000, hits: map[string]int{}}
	pace := 150 * time.Millisecond
	api := seriesSyncAPI(t, f, crawlTuning{Pace: pace, IdleAfter: time.Hour})
	api.touchSpotifyUse()
	openArtist(t, api, "a")
	openArtist(t, api, "b")
	api.lastSpotifyUse.Store(0) // the UI goes idle: the sync may start
	time.Sleep(4 * pace)
	f.mu.Lock()
	stamps := append([]time.Time(nil), f.at[2:]...) // after the two interactive first pages
	f.mu.Unlock()
	if len(stamps) < 2 || len(stamps) > 5 {
		t.Fatalf("%d background pages in %s with pace %s", len(stamps), 4*pace, pace)
	}
	for i := 1; i < len(stamps); i++ {
		if gap := stamps[i].Sub(stamps[i-1]); gap < pace-20*time.Millisecond {
			t.Fatalf("background pages %s apart, pace is %s", gap, pace)
		}
	}
	// Both series advance in turns instead of one blocking the other.
	f.mu.Lock()
	a, b := f.hits["a@10"], f.hits["b@10"]
	f.mu.Unlock()
	if a != 1 || b != 1 {
		t.Fatalf("second pages fetched a=%d b=%d, want both", a, b)
	}

	// Touch use pauses the sync (idle rule).
	busy := seriesSyncAPI(t, &fakeSpotifyCatalog{albums: map[string]int{"c": 100}, window: time.Second, quota: 1000, hits: map[string]int{}}, crawlTuning{IdleAfter: time.Hour})
	busy.touchSpotifyUse()
	openArtist(t, busy, "c")
	time.Sleep(100 * time.Millisecond)
	if loaded, _, _ := busy.crawlProgress("c"); loaded != artistFirstChunk {
		t.Fatalf("sync ran while the UI was in use: %d albums", loaded)
	}
}

// A restart resumes at the persisted page; earlier pages are not fetched
// again, and the boot scan waits for StartDelay.
func TestSeriesSyncResumesAfterRestart(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"big": 120}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{IdleAfter: time.Hour})
	api.touchSpotifyUse()
	openArtist(t, api, "big") // page 1; the busy UI keeps the sync out
	st, _ := api.loadCrawl("big")
	if st.Complete || len(st.Albums) != 10 || st.OpenedAt.IsZero() {
		t.Fatalf("state after open: %d albums complete=%v opened=%v", len(st.Albums), st.Complete, st.OpenedAt)
	}

	// "Reboot": fresh API on the same database.
	api2, _ := spotifyContentTestAPI(t, f.mux())
	api2.Store.Close()
	api2.Store = api.Store
	if err := api2.SpotifyWebAPI.SetLimits(spotify.Limits{PerWindow: 120, PerHour: 5000, PerDay: 50000, BackgroundGapMS: 500}); err != nil {
		t.Fatal(err)
	}
	api2.SpotifyWebAPI.SetSpacing(15*time.Millisecond, 45*time.Millisecond)
	api2.CrawlTuning = &crawlTuning{Poll: 5 * time.Millisecond, Rescan: time.Hour, StartDelay: 100 * time.Millisecond, KeepFor: time.Hour}
	t.Cleanup(api2.Shutdown)
	restoreNet := networkState
	networkState = func() (bool, string) { return true, "eth0" }
	t.Cleanup(func() { networkState = restoreNet })
	api2.ResumeSpotifyCrawls()
	time.Sleep(50 * time.Millisecond)
	if n := f.requestCount(); n != 1 {
		t.Fatalf("requests before StartDelay: %d", n)
	}
	waitFor(t, "the resumed series to complete", 10*time.Second, func() bool {
		_, complete, _ := api2.crawlProgress("big")
		return complete
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hits["big@0"] != 1 {
		t.Fatalf("page 1 fetched again after the restart: %v", f.hits)
	}
	if f.requests != 12 {
		t.Fatalf("%d requests for 12 pages", f.requests)
	}
}

// A complete series whose refresh is due learns a new episode with one
// request, keeps everything it knew, and its cache entry is rewritten (it
// must not expire from the 30-day retention while in use).
func TestSeriesSyncDetectsNewEpisode(t *testing.T) {
	total := 30
	f := &fakeSpotifyCatalog{albums: map[string]int{"s": total}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{RefreshEvery: time.Hour, KeepFor: 24 * time.Hour})
	var known []spotify.CatalogAlbum
	for i := 1; i < total; i++ { // everything but the newest episode s-0
		known = append(known, spotify.CatalogAlbum{ID: fmt.Sprintf("s-%d", i), Name: fmt.Sprintf("Folge %d", i), ReleaseDate: fmt.Sprintf("%d-01-01", 2000+(total-i)%25)})
	}
	api.saveCrawl("s", artistCrawl{Albums: known, Complete: true, Total: total - 1, CheckedAt: time.Now().Add(-2 * time.Hour), OpenedAt: time.Now().Add(-time.Hour)})
	api.scanSeriesSync()
	waitFor(t, "the refresh", 5*time.Second, func() bool {
		st, _ := api.loadCrawl("s")
		return len(st.Albums) == total
	})
	st, _ := api.loadCrawl("s")
	if st.Albums[0].ID != "s-0" || !st.Complete || time.Since(st.CheckedAt) > time.Minute {
		t.Fatalf("after refresh: first=%s complete=%v checked=%v", st.Albums[0].ID, st.Complete, st.CheckedAt)
	}
	if n := f.requestCount(); n != 1 {
		t.Fatalf("a refresh with one new episode must cost one request, got %d", n)
	}
	// Not due again: a second scan costs nothing.
	api.scanSeriesSync()
	time.Sleep(50 * time.Millisecond)
	if n := f.requestCount(); n != 1 {
		t.Fatalf("a fresh series was refreshed again: %d requests", n)
	}
	if purged, err := api.Store.PurgeSpotifyCache(time.Minute); err != nil || purged != 0 {
		t.Fatalf("the refreshed series must count as freshly written: purged=%d err=%v", purged, err)
	}
}

// Series nobody opened cost nothing, also with the periodic scan running;
// a series opened long ago and not part of the box content is left to the
// cache retention.
func TestSeriesSyncLeavesUnusedSeriesAlone(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"added": 60, "old": 60}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{KeepFor: 24 * time.Hour})
	if _, err := api.Store.InsertSpotifyContentItem(storeArtistItem("added")); err != nil {
		t.Fatal(err)
	}
	api.saveCrawl("old", artistCrawl{Albums: []spotify.CatalogAlbum{{ID: "old-0", Name: "Folge 0"}}, Next: "/artists/old/albums?offset=10", OpenedAt: time.Now().Add(-48 * time.Hour)})
	api.scanSeriesSync()
	time.Sleep(100 * time.Millisecond)
	if n := f.requestCount(); n != 0 {
		t.Fatalf("unused series cost %d requests", n)
	}
}

// Opening the same series repeatedly never runs two jobs for it.
func TestSeriesSyncDeduplicatesJobs(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"d": 50}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{})
	for i := 0; i < 5; i++ {
		openArtist(t, api, "d")
		api.scanSeriesSync()
	}
	waitFor(t, "completion", 10*time.Second, func() bool {
		_, complete, _ := api.crawlProgress("d")
		return complete
	})
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, n := range f.hits {
		if n != 1 {
			t.Fatalf("page %s fetched %d times", key, n)
		}
	}
	if f.requests != 5 {
		t.Fatalf("%d requests for 5 pages", f.requests)
	}
}

// Network/server errors drop the series until the next scan: no retry loop.
// A removed artist (404) is marked complete so it is not asked again before
// its regular refresh.
func TestSeriesSyncErrorsDoNotLoop(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"e": 50}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{KeepFor: time.Hour})
	api.saveCrawl("e", artistCrawl{Albums: []spotify.CatalogAlbum{{ID: "e-0", Name: "Folge 0"}}, Next: "/artists/e/albums?include_groups=album,single&limit=10&offset=10", OpenedAt: time.Now()})
	f.mu.Lock()
	f.failWith = http.StatusBadGateway
	f.mu.Unlock()
	api.scanSeriesSync()
	time.Sleep(200 * time.Millisecond)
	if n := f.requestCount(); n != 1 {
		t.Fatalf("server error retried %d times", n)
	}
	f.mu.Lock()
	f.failWith = http.StatusNotFound
	f.mu.Unlock()
	api.scanSeriesSync()
	waitFor(t, "the 404 to retire the series", 5*time.Second, func() bool {
		_, complete, _ := api.crawlProgress("e")
		return complete
	})
	api.scanSeriesSync()
	time.Sleep(100 * time.Millisecond)
	if n := f.requestCount(); n != 2 {
		t.Fatalf("removed artist asked %d times", n)
	}
}

// The series sync runs as background traffic: the Web API client keeps its
// share small so a tap is never refused because of the sync.
func TestSeriesSyncLeavesBudgetForTaps(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"big": 500, "tap": 20}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := seriesSyncAPI(t, f, crawlTuning{})
	api.SpotifyWebAPI.SetLimitsUnchecked(spotify.Limits{PerWindow: 50, PerHour: 40, PerDay: 1000, BackgroundGapMS: 1})
	openArtist(t, api, "big")
	// Background work stops once the hour holds 25 % of its budget.
	waitFor(t, "the background share to be used up", 10*time.Second, func() bool {
		return api.SpotifyWebAPI.Usage().Hour >= 10
	})
	time.Sleep(200 * time.Millisecond)
	if u := api.SpotifyWebAPI.Usage(); u.Hour > 10 || u.DayByCause["background"] > 9 {
		t.Fatalf("background exceeded its share of an hourly budget of 40: %+v", u)
	}
	if _, err := api.spotifyChildren(context.Background(), spotify.ResourceArtist, "tap"); err != nil {
		t.Fatalf("tap refused while the series sync ran: %v", err)
	}
}
