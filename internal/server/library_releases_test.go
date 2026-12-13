package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	podcastprovider "mupibox/internal/providers/podcast"

	"mupibox/internal/store"
)

func TestLatestReleaseDateIgnoresInvalidAndPartialSpotifyDates(t *testing.T) {
	if got := maxPublishedDate("2025-09-12", "2026-10-25", "2026-10-02T12:00:00Z", "2026", "2026-10", "invalid"); got != "2026-10-25" {
		t.Fatalf("latest publication date = %q", got)
	}
	if got := maxPublishedDate("2026", "2026-10", "invalid"); got != "" {
		t.Fatalf("incomplete or invalid Spotify dates must not look recently published: %q", got)
	}
}

func TestLibraryRecentEndpointHasNoProviderRequestsWhenIdle(t *testing.T) {
	api, _ := localTestAPI(t)
	response := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/recent", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET recent %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Latest   map[string]string `json:"latest"`
		Checking bool              `json:"checking"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Checking {
		t.Fatal("an empty library must not start remote provider requests")
	}
}

func TestRecentSpotifyArtistUsesCacheOnly(t *testing.T) {
	api, _ := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api.Store = db
	type ctx struct {
		Albums []ctxAlbum `json:"albums"`
	}
	body, err := json.Marshal(ctx{Albums: []ctxAlbum{
		{Name: "Old", ReleaseDate: "2023-05-01"},
		{Name: "New Hörspiel", ReleaseDate: "2026-10-25"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Store.SetSpotifyCache(ctxAlbumsCacheType, "series-1", string(body), crawlStateTTL); err != nil {
		t.Fatal(err)
	}
	if got := api.recentKnownFor(ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "series-1"}); got != "2026-10-25" {
		t.Fatalf("expected latest cached Spotify album, got %q", got)
	}
	children := api.ctxAlbumChildren("series-1", ctxAlbums{Albums: []ctxAlbum{
		{Key: "new", AlbumID: "album-1", Name: "Neue Folge", ReleaseDate: "2026-10-25"},
	}})
	if len(children) != 1 || children[0].ReleaseDate != "2026-10-25" {
		t.Fatalf("Spotify album browse cards need publication dates for NEW badges: %+v", children)
	}
	if got := api.recentKnownFor(ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "uncached"}); got != "" {
		t.Fatalf("uncached artist must not be fetched in background: %q", got)
	}
	if got := releaseBrowseKey(ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: "series-1"}); !strings.HasPrefix(got, "spotify:artist:") {
		t.Fatalf("unusable stable card key %q", got)
	}
}

func TestLibraryRecentFindsNewPodcastEpisodeWithoutRepeatedRequests(t *testing.T) {
	var requests atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`<rss><channel><title>Bobby und Max</title>
<item><title>Neue Folge</title><guid>weekly</guid>
<pubDate>Sun, 25 Oct 2026 12:00:00 GMT</pubDate>
<enclosure url="https://example.com/weekly.mp3" type="audio/mpeg"/></item>
</channel></rss>`))
	}))
	defer feed.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "weekly", Provider: "podcast", SourceType: "feed", SourceRef: feed.URL, Labels: map[string]string{"de": "Bobby und Max"}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t), Podcast: podcastprovider.NewClientWithHTTP(feed.Client(), time.Hour)}
	defer api.Shutdown()
	h := api.Handler()
	latest := func() (map[string]string, bool) {
		rec := ttsRequest(t, h, http.MethodGet, "/api/library/recent", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d: %s", rec.Code, rec.Body.String())
		}
		var response struct {
			Latest   map[string]string `json:"latest"`
			Checking bool              `json:"checking"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Latest, response.Checking
	}
	_, checking := latest()
	if !checking {
		t.Fatal("should initiate an asynchronous podcast check")
	}
	key := releaseBrowseKey(ContentBrowseTarget{Provider: "podcast", Type: "feed", ID: feed.URL})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		values, busy := latest()
		if !busy {
			if values[key] != "2026-10-25T12:00:00Z" {
				t.Fatalf("new episode release date not visible on followed feed: %v", values)
			}
			if requests.Load() != 1 {
				t.Fatalf("expected just one request, got %d", requests.Load())
			}
			latest()
			if requests.Load() != 1 {
				t.Fatal("repeated browsing triggered another RSS request")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("subscription scan did not finish")
}
