package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// A display status poll is a pure read, regardless of whether the artist
// catalog is empty, partial, or still warming in the background.
func TestHybridArtistPollHasZeroSpotifyTraffic(t *testing.T) {
	f := &fakeSpotifyCatalog{
		albums: map[string]int{"series": 220},
		window: time.Second, quota: 1000, hits: map[string]int{},
	}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	h := api.Handler()
	path := "/api/content/browse?provider=spotify&type=artist&id=series"
	first := ttsRequest(t, h, http.MethodGet, path, "")
	if first.Code != http.StatusOK {
		t.Fatalf("first browse: %d %s", first.Code, first.Body.String())
	}
	for i := 0; i < 20; i++ {
		w := ttsRequest(t, h, http.MethodGet, path+"&poll=1", "")
		if w.Code != http.StatusOK {
			t.Fatalf("poll %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	f.mu.Lock()
	calls := f.requests
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("one initial page + 20 cache polls must cost one Spotify request, got %d", calls)
	}
	for i := 0; i < 2; i++ {
		w := ttsRequest(t, h, http.MethodGet, path+"&load_more=1", "")
		if w.Code != http.StatusOK {
			t.Fatalf("load more %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	f.mu.Lock()
	calls = f.requests
	f.mu.Unlock()
	if calls != 3 {
		t.Fatalf("each intentional load-more must cost one page, got %d total requests", calls)
	}
}

func TestHybridShowOnePagePollAndOnDemand(t *testing.T) {
	api, show := showTestAPI(t)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	show.setDates(days("2026-10-25", 128, -1)...)
	h := api.Handler()
	path := "/api/content/browse?provider=spotify&type=show&id=show1"
	first := ttsRequest(t, h, http.MethodGet, path, "")
	if first.Code != http.StatusOK {
		t.Fatalf("first show: %d %s", first.Code, first.Body.String())
	}
	if show.requests.Load() != 1 {
		t.Fatalf("opening a 128-episode show must cost one call, got %d", show.requests.Load())
	}
	for i := 0; i < 12; i++ {
		w := ttsRequest(t, h, http.MethodGet, path+"&poll=1", "")
		if w.Code != http.StatusOK {
			t.Fatalf("poll %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if show.requests.Load() != 1 {
		t.Fatalf("12 polls must cost zero additional calls, got %d", show.requests.Load())
	}
	for _, want := range []int{100, 128} {
		w := ttsRequest(t, h, http.MethodGet, path+"&load_more=1", "")
		if w.Code != http.StatusOK {
			t.Fatalf("load more: %d %s", w.Code, w.Body.String())
		}
		episodes, found, _ := api.cachedShowEpisodes("show1")
		if !found || len(episodes) != want {
			t.Fatalf("expected %d cached episodes, got %d", want, len(episodes))
		}
	}
	if show.requests.Load() != 3 {
		t.Fatalf("the full 128 episodes must need three calls, got %d", show.requests.Load())
	}
}

func TestHybridShowCachedDataSurvivesQuotaLockout(t *testing.T) {
	api, show := showTestAPI(t)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	show.setDates(days("2026-10-25", 128, -1)...)
	path := "/api/content/browse?provider=spotify&type=show&id=show1"
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); w.Code != http.StatusOK {
		t.Fatalf("first show %d %s", w.Code, w.Body.String())
	}
	api.SpotifyWebAPI.RestoreBlock(time.Now().Add(time.Hour))
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); w.Code != http.StatusOK {
		t.Fatalf("cached show should browse during lockout: %d %s", w.Code, w.Body.String())
	}
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path+"&poll=1", ""); w.Code != http.StatusOK {
		t.Fatalf("cache poll during lockout: %d", w.Code)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1", ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("more episodes must respect Spotify block: %d", w.Code)
	}
	if show.requests.Load() != 1 {
		t.Fatalf("no Spotify calls during lockout, got %d", show.requests.Load())
	}
}
func TestHybridPreviouslyWarmedArtistPageIsFree(t *testing.T) {
	f := &fakeSpotifyCatalog{
		albums: map[string]int{"series": 220},
		window: time.Second, quota: 1000, hits: map[string]int{},
	}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	path := "/api/content/browse?provider=spotify&type=artist&id=series"
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if _, err := api.crawlStep(context.Background(), "series"); err != nil {
		t.Fatal(err) // simulate one successful background prefetch
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1&known_count=10", "")
	if w.Code != 200 {
		t.Fatalf("cached page: %d %s", w.Code, w.Body.String())
	}
	f.mu.Lock()
	calls := f.requests
	f.mu.Unlock()
	if calls != 2 {
		t.Fatalf("prepared second page should cost nothing on tap, got %d calls", calls)
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1&known_count=20", "")
	if w.Code != 200 {
		t.Fatalf("third page: %d %s", w.Code, w.Body.String())
	}
	f.mu.Lock()
	calls = f.requests
	f.mu.Unlock()
	if calls != 3 {
		t.Fatalf("third page requires exactly one new request, got %d", calls)
	}
}

func TestHybridPreviouslyWarmedPodcastPageIsFree(t *testing.T) {
	api, show := showTestAPI(t)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	show.setDates(days("2026-10-25", 128, -1)...)
	path := "/api/content/browse?provider=spotify&type=show&id=show1"
	if w := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if _, err := api.loadMoreShowEpisodes(context.Background(), "show1"); err != nil {
		t.Fatal(err) // simulate one successful background prefetch
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1&known_count=50", "")
	if w.Code != 200 || show.requests.Load() != 2 {
		t.Fatalf("prepared second page should cost nothing on tap: %d, calls %d", w.Code, show.requests.Load())
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1&known_count=100", "")
	if w.Code != 200 || show.requests.Load() != 3 {
		t.Fatalf("third page should cost one call: %d, calls %d", w.Code, show.requests.Load())
	}
}

func TestHybridFlattenHomeNeverStartsArtistWebAPICrawl(t *testing.T) {
	f := &fakeSpotifyCatalog{
		albums: map[string]int{"series": 220},
		window: time.Second, quota: 1000, hits: map[string]int{},
	}
	api := newCrawlTestAPI(t, f)
	// Home polling frequently schedules a flatten probe. These probes may
	// access the local playback context but never the Spotify Web API.
	for i := 0; i < 10; i++ {
		api.scheduleFlattenArtistRefresh("series")
	}
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	calls := f.requests
	f.mu.Unlock()
	if calls != 0 {
		t.Fatalf("ten flatten/home polls must consume zero Web API calls, got %d", calls)
	}
}

func TestHybridAdminArtistRefreshIsBoundedToOnePage(t *testing.T) {
	f := &fakeSpotifyCatalog{
		albums: map[string]int{"series": 220},
		window: time.Second, quota: 1000, hits: map[string]int{},
	}
	api := newCrawlTestAPI(t, f)
	api.forceArtistRefresh("series")
	waitFor(t, "one admin refresh page", 3*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.requests == 1
	})
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	calls := f.requests
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("one admin refresh must not crawl all 220 albums, got %d calls", calls)
	}
}

func TestHybridPartialShowRefresh(t *testing.T) {
	api, show := showTestAPI(t)
	api.CrawlTuning = &crawlTuning{IdleAfter: 2 * time.Hour, Poll: 5 * time.Millisecond}
	api.touchSpotifyUse()
	initial := days("2026-01-01", 128, -1)
	show.setDates(initial...)
	first, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(first) != 50 {
		t.Fatalf("initial page: %v %d", err, len(first))
	}
	expireShowCheck(t, api)
	show.setDates(append([]string{"2026-01-03", "2026-01-02"}, initial...)...)
	fresh, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(fresh) != 52 || show.requests.Load() != 2 {
		t.Fatalf("refreshed partial page: %v %d calls=%d", err, len(fresh), show.requests.Load())
	}
}

// An artist whose first 8/10 releases are explicitly excluded shows two
// visible albums. The UI sends known_count=2, not the ten cached raw items.
// Loading more must fetch a new page instead of repeatedly returning the
// same two entries; changing exclusions in Admin must NOT be required.
func TestFilteredArtistLoadMoreCountsVisibleReleases(t *testing.T) {
	f := &fakeSpotifyCatalog{albums: map[string]int{"series": 30}, window: time.Second, quota: 1000, hits: map[string]int{}}
	api := newCrawlTestAPI(t, f)
	api.CrawlTuning = &crawlTuning{IdleAfter: time.Hour, Poll: 5 * time.Millisecond}
	path := "/api/content/browse?provider=spotify&type=artist&id=series"
	if r := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); r.Code != 200 {
		t.Fatalf("initial browse: %d %s", r.Code, r.Body.String())
	}
	hidden := make([]string, 8)
	for i := range hidden {
		hidden[i] = fmt.Sprintf("series-%d", i)
	}
	if err := api.Store.ReplaceHiddenSpotifyArtistAlbums("series", hidden); err != nil {
		t.Fatal(err)
	}
	if r := ttsRequest(t, api.Handler(), http.MethodGet, path+"&poll=1", ""); r.Code != 200 {
		t.Fatalf("poll: %d %s", r.Code, r.Body.String())
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, path+"&load_more=1&known_count=2", "")
	if w.Code != 200 {
		t.Fatalf("load more: %d %s", w.Code, w.Body.String())
	}
	var data struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Items) != 12 {
		t.Fatalf("visible list did not expand: got %d: %s", len(data.Items), w.Body.String())
	}
	f.mu.Lock()
	requests := f.requests
	f.mu.Unlock()
	if requests != 2 {
		t.Fatalf("expected exactly one additional Spotify page, got %d calls", requests)
	}
}
