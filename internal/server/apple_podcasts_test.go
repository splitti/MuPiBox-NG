package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	applepodcastsprovider "mupibox/internal/providers/applepodcasts"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

func TestApplePodcastsSearchFeedsExistingOfflinePodcastFlow(t *testing.T) {
	audio := []byte("ID3-apple-podcast")
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			if r.URL.Query().Get("media") != "podcast" || r.URL.Query().Get("entity") != "podcast" {
				t.Fatalf("unexpected Apple query: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"resultCount":1,"results":[{"collectionId":42,"collectionName":"Apple Found Cast","artistName":"Publisher","feedUrl":"` + upstream.URL + `/feed.xml","collectionViewUrl":"https://podcasts.apple.com/de/podcast/id42","trackCount":1,"primaryGenreName":"Kids"}]}`))
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<rss><channel><title>Apple Found Cast</title>
<item><title>Offline Folge</title><guid>apple-offline-one</guid><pubDate>Wed, 30 Sep 2026 10:00:00 GMT</pubDate>
<enclosure url="` + upstream.URL + `/audio.mp3" type="audio/mpeg"/></item></channel></rss>`))
		case "/audio.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audio)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	apple := applepodcastsprovider.NewClientWithHTTP(upstream.Client(), time.Minute)
	apple.Endpoint = upstream.URL + "/search"
	api := &API{
		Store:               db,
		ApplePodcasts:       apple,
		Podcast:             podcastprovider.NewClientWithHTTP(upstream.Client(), time.Minute),
		PodcastDownloadHTTP: upstream.Client(),
		PodcastOfflineDir:   t.TempDir(),
	}
	defer api.Shutdown()
	handler := api.Handler()

	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/apple-podcasts/search?q=Maus&country=DE", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", w.Code, w.Body.String())
	}
	var result struct {
		Items []applepodcastsprovider.SearchResult `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].FeedURL == "" {
		t.Fatalf("unexpected search result: %#v", result.Items)
	}
	feedURL := result.Items[0].FeedURL

	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{
			ID: "apple-found", Labels: map[string]string{"de": result.Items[0].Title},
			Provider: "podcast", SourceType: "feed", SourceRef: feedURL,
			OfflineCacheMode: "off", ChildOfflineDownloads: true,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	w = ttsRequest(t, handler, http.MethodGet, "/api/podcast/feed?url="+url.QueryEscape(feedURL), "")
	if w.Code != http.StatusOK {
		t.Fatalf("feed status=%d body=%s", w.Code, w.Body.String())
	}
	var feed podcastFeedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) != 1 || !feed.Items[0].OfflineChildManage {
		t.Fatalf("Apple-selected feed did not use normal podcast capabilities: %#v", feed.Items)
	}
	episodeID := feed.Items[0].ProviderID

	body := `{"feed_url":"` + feedURL + `","episode_id":"` + episodeID + `"}`
	w = ttsRequest(t, handler, http.MethodPost, "/api/podcast/offline/download", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("download status=%d body=%s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if meta, ok := api.readPodcastOfflineMeta(episodeID); ok {
			if meta.Provider != "podcast" || meta.ContextID != feedURL || meta.SizeBytes != int64(len(audio)) {
				t.Fatalf("unexpected offline metadata: %#v", meta)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("offline download for Apple-discovered podcast did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
