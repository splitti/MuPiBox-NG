package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

func TestPodcastManualOfflineDownloadPlayAndDelete(t *testing.T) {
	audio := []byte("ID3-test-audio")
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<rss><channel><title>Offline Cast</title>
<item><title>Offline One</title><guid>offline-one</guid><pubDate>Mon, 28 Sep 2026 12:00:00 GMT</pubDate>
<enclosure url="` + upstream.URL + `/audio.mp3" type="audio/mpeg"/></item></channel></rss>`))
		case "/audio.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Content-Length", "14")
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
	feedURL := upstream.URL + "/feed.xml"
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{
			ID: "offline-cast", Labels: map[string]string{"de": "Offline Cast"},
			Provider: "podcast", SourceType: "feed", SourceRef: feedURL,
			OfflineCacheMode: "off", ChildOfflineDownloads: true,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	player := testPlayer(t)
	api := &API{
		Store: db, Player: player,
		Podcast:             podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour),
		PodcastDownloadHTTP: upstream.Client(),
		PodcastOfflineDir:   t.TempDir(),
	}
	defer api.Shutdown()
	handler := api.Handler()

	w := ttsRequest(t, handler, http.MethodGet, "/api/podcast/feed?url="+url.QueryEscape(feedURL), "")
	if w.Code != http.StatusOK {
		t.Fatalf("feed status=%d body=%s", w.Code, w.Body.String())
	}
	var feed podcastFeedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) != 1 || !feed.Items[0].OfflineChildManage || feed.Items[0].OfflineState != "online" {
		t.Fatalf("unexpected initial offline state: %#v", feed.Items)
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
			if meta.SizeBytes != int64(len(audio)) || !meta.Pinned {
				t.Fatalf("unexpected metadata: %#v", meta)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("offline download did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}

	w = ttsRequest(t, handler, http.MethodPost, "/api/podcast/play", body)
	if w.Code != http.StatusOK {
		t.Fatalf("play status=%d body=%s", w.Code, w.Body.String())
	}
	status := player.Status()
	if status.State != "playing" || len(status.Queue) != 1 || !strings.Contains(status.Queue[0].Path, "/api/podcast/offline/file/") {
		t.Fatalf("cached episode was not selected for playback: %#v", status)
	}

	w = ttsRequest(t, handler, http.MethodPost, "/api/podcast/offline/delete", body)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
	if _, ok := api.readPodcastOfflineMeta(episodeID); ok {
		t.Fatal("offline episode still exists after delete")
	}
}

func TestPodcastManualOfflineRequiresChildPermission(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feedURL := "https://example.com/feed.xml"
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{
			ID: "locked", Labels: map[string]string{"de": "Locked"},
			Provider: "podcast", SourceType: "feed", SourceRef: feedURL,
			OfflineCacheMode: "off", ChildOfflineDownloads: false,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, PodcastOfflineDir: t.TempDir()}
	body := `{"feed_url":"` + feedURL + `","episode_id":"episode"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/podcast/offline/download", body)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestPodcastAutomaticLatestNDownloadsNewestOnly(t *testing.T) {
	audio := []byte("ID3-auto")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	}))
	defer upstream.Close()

	now := time.Now().UTC()
	feed := podcastprovider.Feed{
		URL: "https://example.com/auto.xml", Title: "Auto Cast",
		Episodes: []podcastprovider.Episode{
			{ID: "older", Title: "Older", AudioURL: upstream.URL + "/older.mp3", Published: now.Add(-time.Hour)},
			{ID: "newest", Title: "Newest", AudioURL: upstream.URL + "/newest.mp3", Published: now},
		},
	}
	api := &API{PodcastDownloadHTTP: upstream.Client(), PodcastOfflineDir: t.TempDir()}
	defer api.Shutdown()
	api.schedulePodcastAutoCache(feed, "1")

	deadline := time.Now().Add(3 * time.Second)
	for {
		if meta, ok := api.readPodcastOfflineMeta("newest"); ok {
			if meta.Pinned {
				t.Fatalf("automatic cache item must not be pinned: %#v", meta)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("automatic newest episode did not download")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, ok := api.readPodcastOfflineMeta("older"); ok {
		t.Fatal("latest-1 cache downloaded an older episode")
	}
}

func TestPodcastOfflineStorageStatusCountsCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "one.mp3"), make([]byte, 1234), 0o640); err != nil {
		t.Fatal(err)
	}
	music := t.TempDir()
	nasImport := filepath.Join(music, "NAS", "Family NAS", "Album")
	if err := os.MkdirAll(nasImport, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nasImport, "track.mp3"), make([]byte, 4321), 0o644); err != nil {
		t.Fatal(err)
	}
	api := &API{PodcastOfflineDir: dir, MusicDir: music}
	status, err := api.offlineStorageStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.TotalBytes == 0 || status.FreeBytes == 0 || status.PodcastCacheBytes != 1234 || status.NASLocalCopyBytes != 4321 {
		t.Fatalf("unexpected storage status: %#v", status)
	}
	if status.Warning != (status.FreePercent <= 10) || status.Critical != (status.FreePercent <= 5) {
		t.Fatalf("warning thresholds do not match free percentage: %#v", status)
	}
}

func TestPodcastFeedFallsBackToPersistentOfflineMetadata(t *testing.T) {
	dir := t.TempDir()
	feedURL := "http://127.0.0.1:1/offline-feed.xml"
	episodeID := "offline-after-restart"
	key := podcastOfflineKey(episodeID)
	audioName := key + ".mp3"
	if err := os.WriteFile(filepath.Join(dir, audioName), []byte("ID3"), 0o640); err != nil {
		t.Fatal(err)
	}
	meta := podcastOfflineMeta{
		Provider: "podcast", MediaID: episodeID, ContextID: feedURL,
		ContextTitle: "Persistent Cast", Title: "Cached Episode",
		FileName: audioName, SizeBytes: 3, Pinned: true,
		DownloadedAt: time.Now().UTC().Format(time.RFC3339),
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, key+".json"), raw, 0o640); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{
			ID: "persistent", Labels: map[string]string{"de": "Persistent"},
			Provider: "podcast", SourceType: "feed", SourceRef: feedURL,
			ChildOfflineDownloads: true,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}
	api := &API{
		Store: db, PodcastOfflineDir: dir,
		Podcast: podcastprovider.NewClientWithHTTP(&http.Client{Timeout: 200 * time.Millisecond}, time.Hour),
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/podcast/feed?url="+url.QueryEscape(feedURL), "")
	if w.Code != http.StatusOK {
		t.Fatalf("offline feed status=%d body=%s", w.Code, w.Body.String())
	}
	var response podcastFeedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Title != "Persistent Cast" || len(response.Items) != 1 || response.Items[0].OfflineState != "offline" {
		t.Fatalf("unexpected offline feed response: %#v", response)
	}
}
