package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

// fakeShow serves GET /shows/show1/episodes in pages of 50, in Spotify's
// order of the show (newest or oldest first), and counts the requests.
type fakeShow struct {
	mu       sync.Mutex
	dates    []string // release date per episode, in listing order
	requests atomic.Int64
	fail     atomic.Bool
	endless  atomic.Bool // pages past the end are empty but claim more
}

func (s *fakeShow) setDates(dates ...string) {
	s.mu.Lock()
	s.dates = dates
	s.mu.Unlock()
}

func (s *fakeShow) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/shows/show1/episodes") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.requests.Add(1)
	if s.fail.Load() {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	s.mu.Lock()
	dates := append([]string(nil), s.dates...)
	s.mu.Unlock()
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	end := max(min(offset+50, len(dates)), offset)
	items := []map[string]any{}
	for i := offset; i < end && i < len(dates); i++ {
		id := "ep-" + dates[i] // one episode per date
		items = append(items, map[string]any{"id": id, "name": "Folge " + dates[i], "uri": "spotify:episode:" + id, "release_date": dates[i]})
	}
	var next any
	if end < len(dates) || s.endless.Load() {
		next = fmt.Sprintf("https://api.spotify.com/v1/shows/show1/episodes?limit=50&offset=%d", end)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "next": next, "total": len(dates)})
}

func showTestAPI(t *testing.T) (*API, *fakeShow) {
	t.Helper()
	show := &fakeShow{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", show.serve)
	api, _ := spotifyContentTestAPI(t, mux)
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	return api, show
}

func days(from string, n int, step int) []string {
	start, _ := time.Parse("2006-01-02", from)
	out := make([]string, n)
	for i := range out {
		out[i] = start.AddDate(0, 0, i*step).Format("2006-01-02")
	}
	return out
}

func episodeIDs(episodes []spotify.CatalogEpisode) string {
	ids := make([]string, len(episodes))
	for i, episode := range episodes {
		ids[i] = strings.TrimPrefix(episode.ID, "ep-")
	}
	return strings.Join(ids, ",")
}

// expireShowCheck makes the next open check for new episodes.
func expireShowCheck(t *testing.T, api *API) {
	t.Helper()
	cached, found, _ := api.cachedShowEpisodes("show1")
	if !found {
		t.Fatal("no cached list")
	}
	api.cacheMeta("show-episodes", "show1", cached, -time.Second)
}

// The full list is fetched once; until the check is due an open costs no
// request; then only the newest page is read and new episodes are added.
func TestShowOpenReadsOnlyTheNewestPage(t *testing.T) {
	api, show := showTestAPI(t)
	api.touchSpotifyUse()              // production touch routes record this before browsing
	all := days("2026-01-01", 120, -1) // newest first, 3 pages
	show.setDates(all...)
	episodes, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(episodes) != 50 || show.requests.Load() != 1 {
		t.Fatalf("first open must fetch one 50-episode page: %v %d episodes, %d requests", err, len(episodes), show.requests.Load())
	}
	for _, want := range []int{100, 120} {
		episodes, err = api.loadMoreShowEpisodes(context.Background(), "show1")
		if err != nil || len(episodes) != want {
			t.Fatalf("on-demand page: %v %d episodes, want %d", err, len(episodes), want)
		}
	}
	if show.requests.Load() != 3 {
		t.Fatalf("three pages must cost three requests, got %d", show.requests.Load())
	}
	if _, err := api.showEpisodes(context.Background(), "show1"); err != nil || show.requests.Load() != 3 {
		t.Fatalf("an open before the check is due must not ask Spotify: %v %d", err, show.requests.Load())
	}

	expireShowCheck(t, api)
	show.setDates(append([]string{"2026-01-03", "2026-01-02"}, all...)...)
	episodes, err = api.showEpisodes(context.Background(), "show1")
	if err != nil || len(episodes) != 122 || show.requests.Load() != 4 {
		t.Fatalf("check: %v %d episodes, %d requests", err, len(episodes), show.requests.Load())
	}
	if got := episodeIDs(episodes[:3]); got != "2026-01-03,2026-01-02,2026-01-01" {
		t.Fatalf("new episodes go first: %s", got)
	}
	if _, err := api.showEpisodes(context.Background(), "show1"); err != nil || show.requests.Load() != 4 {
		t.Fatalf("the check counts as fresh again: %v %d", err, show.requests.Load())
	}
}

// A serial show lists its oldest episode first: the new ones are read from
// the pages after the cached ones.
func TestShowOldestFirstReadsThePagesAfterTheCachedOnes(t *testing.T) {
	api, show := showTestAPI(t)
	api.touchSpotifyUse()
	all := days("2025-01-01", 120, 1) // oldest first
	show.setDates(all...)
	if _, err := api.showEpisodes(context.Background(), "show1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := api.loadMoreShowEpisodes(context.Background(), "show1"); err != nil {
			t.Fatal(err)
		}
	}
	before := show.requests.Load()
	expireShowCheck(t, api)
	show.setDates(append(all, "2025-06-01")...)
	episodes, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(episodes) != 121 || episodeIDs(episodes[120:]) != "2025-06-01" {
		t.Fatalf("%v %d %s", err, len(episodes), episodeIDs(episodes[len(episodes)-1:]))
	}
	if n := show.requests.Load() - before; n != 2 {
		t.Fatalf("first page plus the page after the cached ones, got %d requests", n)
	}
}

// A failed check (limit, lockout, no network) shows the cached list.
func TestShowCheckFailureShowsTheCachedList(t *testing.T) {
	api, show := showTestAPI(t)
	show.setDates(days("2026-01-01", 3, -1)...)
	if _, err := api.showEpisodes(context.Background(), "show1"); err != nil {
		t.Fatal(err)
	}
	expireShowCheck(t, api)
	show.fail.Store(true)
	episodes, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(episodes) != 3 {
		t.Fatalf("%v %d", err, len(episodes))
	}
}

// A listing that keeps claiming more pages without delivering any must not
// loop: an empty page ends the check.
func TestShowCheckStopsAtAnEmptyPage(t *testing.T) {
	api, show := showTestAPI(t)
	show.setDates(days("2026-01-01", 3, -1)...)
	if _, err := api.showEpisodes(context.Background(), "show1"); err != nil {
		t.Fatal(err)
	}
	expireShowCheck(t, api)
	all := days("2026-05-01", 60, -1) // 60 new ones: the whole first page is new
	show.setDates(all...)
	show.endless.Store(true)
	before := show.requests.Load()
	episodes, err := api.showEpisodes(context.Background(), "show1")
	if err != nil || len(episodes) != 63 {
		t.Fatalf("%v %d", err, len(episodes))
	}
	if n := show.requests.Load() - before; n != 3 {
		t.Fatalf("two pages plus one empty page, got %d requests", n)
	}
}
