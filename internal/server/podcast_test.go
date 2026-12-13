package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/artwork"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

func podcastTestFeed() string {
	return `<?xml version="1.0"?><rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel>
<title>NASA Test Podcast</title><description>Space</description><itunes:image href="https://example.com/feed.jpg"/>
<item><title>Episode One</title><guid>episode-one</guid><pubDate>Sun, 27 Sep 2026 12:00:00 GMT</pubDate><itunes:duration>42:30</itunes:duration>
<description>Moon and Mars</description><enclosure url="https://cdn.example.com/e1.mp3" type="audio/mpeg"/></item>
</channel></rss>`
}

func TestHomePodcastRowIsBrowseContainerWithoutFetchingFeed(t *testing.T) {
	hits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(podcastTestFeed()))
	}))
	defer upstream.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "nasa", Labels: map[string]string{"de": "NASA"}, Provider: "podcast", SourceType: "feed", SourceRef: upstream.URL}},
	}}}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t), Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != http.StatusOK {
		t.Fatalf("home status=%d body=%s", w.Code, w.Body.String())
	}
	if hits != 0 {
		t.Fatalf("Home must not fetch the feed eagerly, hits=%d", hits)
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	item := home.Categories[0].Rows[0].Items[0]
	if item.Provider != "podcast" || item.PodcastBrowse == nil || item.PodcastBrowse.FeedURL != upstream.URL {
		t.Fatalf("unexpected podcast home item: %#v", item)
	}
	if !item.Capabilities.CanBrowse || item.Capabilities.CanPlay {
		t.Fatalf("podcast feed capabilities wrong: %#v", item.Capabilities)
	}
}

func TestAdminPodcastMetadataIsSmallAndDoesNotTriggerOfflineCache(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(podcastTestFeed()))
	}))
	defer upstream.Close()
	api := &API{Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour)}
	handler := api.Handler()
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/podcast/metadata?url="+url.QueryEscape(upstream.URL), "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var result map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["title"] != "NASA Test Podcast" || result["cover"] != "https://example.com/feed.jpg" {
		t.Fatalf("metadata=%#v", result)
	}
	if _, ok := result["items"]; ok {
		t.Fatalf("metadata should not return episode items: %#v", result)
	}
	w = ttsRequest(t, handler, http.MethodGet, "/api/admin/podcast/metadata?url=file%3A%2F%2F%2Fetc%2Fpasswd", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsafe URL status=%d", w.Code)
	}
}

func TestPodcastFeedRouteReturnsPlayableEpisodeMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(podcastTestFeed()))
	}))
	defer upstream.Close()
	api := &API{Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/podcast/feed?url="+url.QueryEscape(upstream.URL), "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var response podcastFeedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Title != "NASA Test Podcast" || !response.Complete || response.Total != 1 {
		t.Fatalf("unexpected response: %#v", response)
	}
	ep := response.Items[0]
	if ep.ProviderType != "podcast-episode" || ep.Name != "Episode One" || ep.StreamURL != "https://cdn.example.com/e1.mp3" {
		t.Fatalf("unexpected episode: %#v", ep)
	}
	if ep.FeedURL != upstream.URL || ep.FeedTitle != "NASA Test Podcast" || ep.DurationMS != 2550000 {
		t.Fatalf("episode context/duration wrong: %#v", ep)
	}
	if !ep.Capabilities.CanPlay || !ep.Capabilities.CanTTS {
		t.Fatalf("episode capabilities wrong: %#v", ep.Capabilities)
	}
	if ep.SpeechSourceType != "podcast-episode" || ep.SpeechSourceRef == "" {
		t.Fatalf("podcast episode TTS source missing: %#v", ep)
	}
}

func TestPodcastFeedRouteRejectsUnsafeScheme(t *testing.T) {
	api := &API{Podcast: podcastprovider.NewClientWithHTTP(http.DefaultClient, time.Hour)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/podcast/feed?url=file%3A%2F%2F%2Fetc%2Fpasswd", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsafe feed status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestPodcastFeedPlaybackTargetStartsNewestEpisode(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss><channel><title>Test Cast</title>
<item><title>Older</title><guid>old</guid><pubDate>Sat, 26 Sep 2026 12:00:00 GMT</pubDate><enclosure url="https://cdn.example.com/old.mp3" type="audio/mpeg"/></item>
<item><title>Newest</title><guid>new</guid><pubDate>Mon, 28 Sep 2026 12:00:00 GMT</pubDate><enclosure url="https://cdn.example.com/new.mp3" type="audio/mpeg"/></item>
</channel></rss>`))
	}))
	defer upstream.Close()
	player := testPlayer(t)
	api := &API{Player: player, Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour)}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "podcast-feed", ID: upstream.URL}); err != nil {
		t.Fatal(err)
	}
	status := player.Status()
	if status.State != "playing" || status.Folder != "Test Cast" || len(status.Queue) != 1 {
		t.Fatalf("unexpected podcast playback status: %#v", status)
	}
	if status.Queue[0].Title != "Newest" || status.Queue[0].Provider != "podcast" {
		t.Fatalf("latest episode not selected: %#v", status.Queue[0])
	}
}

func TestPodcastHomeUsesPersistedArtworkCacheBeforeFeedIsOpened(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feedURL := "https://example.com/persisted-feed.xml"
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "saved", Labels: map[string]string{"de": "Saved"}, Provider: "podcast", SourceType: "feed", SourceRef: feedURL}},
	}}}); err != nil {
		t.Fatal(err)
	}
	cache := artwork.New(t.TempDir())
	diskPath, err := cache.Put(podcastFeedArtworkKey(feedURL), []byte("fake-jpeg-bytes"), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t), ArtworkCache: cache}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("unexpected home shape: %#v", home)
	}
	got := home.Categories[0].Rows[0].Items[0].Cover
	want := "/api/artwork/" + filepath.Base(diskPath)
	if got != want {
		t.Fatalf("cover=%q want persisted cache path %q", got, want)
	}
}

func TestPodcastHomeUsesOfflineMetadataCoverAfterRestart(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feedURL := "https://example.com/offline-feed.xml"
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "offline", Labels: map[string]string{"de": "Offline Cast"}, Provider: "podcast", SourceType: "feed", SourceRef: feedURL}},
	}}}); err != nil {
		t.Fatal(err)
	}
	offlineDir := t.TempDir()
	mediaID := "offline-episode-1"
	audioName := podcastOfflineKey(mediaID) + ".mp3"
	if err := os.WriteFile(filepath.Join(offlineDir, audioName), []byte("audio"), 0640); err != nil {
		t.Fatal(err)
	}
	meta := podcastOfflineMeta{
		Provider: "podcast", MediaID: mediaID, ContextID: feedURL, ContextTitle: "Offline Cast",
		Title: "Episode 1", Cover: "/api/artwork/already-local.jpg", SourceURL: "https://cdn.example.com/ep.mp3",
		FileName: audioName,
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(offlineDir, podcastOfflineKey(mediaID)+".json"), raw, 0640); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t), PodcastOfflineDir: offlineDir}
	home := api.Home()
	got := home.Categories[0].Rows[0].Items[0].Cover
	if got != meta.Cover {
		t.Fatalf("cover=%q want offline metadata cover %q", got, meta.Cover)
	}
}
