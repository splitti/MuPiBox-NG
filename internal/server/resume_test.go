package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/core"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func TestResumeListIncludesSpotifyWithoutLocalLibrary(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "recent", Labels: map[string]string{"de": "Zuletzt gespielt"},
		Rows: []store.Row{{ID: "recent-row", Labels: map[string]string{"de": "Fortsetzen"}, Provider: "resume-list", SourceType: "limit", SourceRef: "10"}},
	}}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveProgress(store.Progress{
		Provider: "spotify", AccountID: "u", MediaID: "spotify:track:t1",
		PositionMS: 90000, DurationMS: 300000, ContextID: "spotify:album:a1",
		Title: "Track 2", Subtitle: "Artist", ContextTitle: "Album One",
		Cover: "https://example.invalid/cover.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("spotify resume item missing without local library: %#v", home)
	}
	item := home.Categories[0].Rows[0].Items[0]
	if item.Provider != "spotify" || item.Title != "Album One" || item.ResumeTarget == nil {
		t.Fatalf("unexpected spotify resume item: %#v", item)
	}
	if item.ResumeTarget.ContextID != "spotify:album:a1" || item.ResumeTarget.MediaID != "spotify:track:t1" || item.ResumeTarget.PositionMS != 90000 {
		t.Fatalf("unexpected resume target: %#v", item.ResumeTarget)
	}
}

func TestSpotifyResumeEndpointRestoresContextTrackAndPosition(t *testing.T) {
	var playBody map[string]any
	var seekBody map[string]any
	live := `{"username":"u","device_id":"d","play_origin":"mupibox","stopped":false,"paused":false,"buffering":false,"volume":30,"volume_steps":100,"track":{"uri":"spotify:track:t2","name":"Episode 2","artist_names":["Artist"],"album_name":"Album One","album_cover_url":"","position":42000,"duration":300000}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/player/play":
			_ = json.NewDecoder(r.Body).Decode(&playBody)
			w.WriteHeader(http.StatusNoContent)
		case "/player/seek":
			_ = json.NewDecoder(r.Body).Decode(&seekBody)
			w.WriteHeader(http.StatusNoContent)
		case "/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(live))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db, Spotify: spotify.NewManager(upstream.URL)}
	body := `{"provider":"spotify","account_id":"u","media_id":"spotify:track:t2","context_id":"spotify:album:a1","position_ms":42000}`
	rec := ttsRequest(t, api.Handler(), http.MethodPost, "/api/resume", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume status=%d body=%s", rec.Code, rec.Body.String())
	}
	if playBody["uri"] != "spotify:album:a1" || playBody["skip_to_uri"] != "spotify:track:t2" {
		t.Fatalf("unexpected play body: %#v", playBody)
	}
	if got := int64(seekBody["position"].(float64)); got != 42000 {
		t.Fatalf("seek position=%d, want 42000", got)
	}
	progress, found, err := db.LoadProgress("spotify", "u", "spotify:track:t2")
	if err != nil || !found {
		t.Fatalf("saved progress missing: %#v found=%v err=%v", progress, found, err)
	}
	if progress.PositionMS != 42000 || progress.ContextID != "spotify:album:a1" || progress.Title != "Episode 2" {
		t.Fatalf("unexpected saved progress: %#v", progress)
	}
}

func TestSpotifyContextSwitchDoesNotRelabelOldTrack(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	api.spotifyProgressContext = "spotify:album:old"
	oldStatus := spotify.Status{
		Connected: true, PlayOrigin: "mupibox",
		Track: &spotify.Track{
			URI: "spotify:track:old", Name: "Old Track", AlbumName: "Old Album",
			PositionMS: 12000, DurationMS: 200000,
		},
	}
	api.observeSpotifyProgress(oldStatus, true)
	api.beginSpotifyProgressContextSwitch("spotify:album:new", "", oldStatus)

	// A delayed status/event for the old track may arrive after Play()
	// has already been requested. It must keep the old context.
	oldStatus.Track.PositionMS = 14000
	api.observeSpotifyProgress(oldStatus, true)
	newStatus := spotify.Status{
		Connected: true, PlayOrigin: "mupibox",
		Track: &spotify.Track{
			URI: "spotify:track:new", Name: "New Track", AlbumName: "New Album",
			PositionMS: 1500, DurationMS: 210000,
		},
	}
	api.observeSpotifyProgress(newStatus, true)

	oldProgress, found, err := db.LoadProgress("spotify", "", "spotify:track:old")
	if err != nil || !found {
		t.Fatalf("old progress missing: %#v found=%v err=%v", oldProgress, found, err)
	}
	if oldProgress.ContextID != "spotify:album:old" {
		t.Fatalf("old track was relabelled to wrong context: %#v", oldProgress)
	}
	newProgress, found, err := db.LoadProgress("spotify", "", "spotify:track:new")
	if err != nil || !found {
		t.Fatalf("new progress missing: %#v found=%v err=%v", newProgress, found, err)
	}
	if newProgress.ContextID != "spotify:album:new" {
		t.Fatalf("new track did not receive pending context: %#v", newProgress)
	}
}

func TestResumeListOnlyShowsAudibleBooksSelectedInBoxContent(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{
		{
			ID: "recent", Labels: map[string]string{"de": "Zuletzt gespielt"},
			Rows: []store.Row{{ID: "recent-row", Labels: map[string]string{"de": "Fortsetzen"}, Provider: "resume-list", SourceType: "limit", SourceRef: "10"}},
		},
		{
			ID: "books", Labels: map[string]string{"de": "Hörbücher"},
			Rows: []store.Row{
				{ID: "single", Labels: map[string]string{"de": "Kinderbuch 1"}, Provider: "audible", SourceType: "book", SourceRef: "KID1"},
				{ID: "series", Labels: map[string]string{"de": "Kinderreihe"}, Provider: "audible", SourceType: "collection", SourceRef: `["KID2","KID3"]`},
			},
		},
	}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, id := range []string{"KID1", "ADULT1", "KID2"} {
		if err = db.SaveProgress(store.Progress{
			Provider: "audible", MediaID: id, ContextID: id,
			PositionMS: 60_000, DurationMS: 600_000, Title: id,
			UpdatedAt: now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Store: db}
	api.audibleLibrary = []audibleSyncItem{
		{ASIN: "KID1", Title: "Kinderbuch 1"},
		{ASIN: "KID2", Title: "Kinderbuch 2"},
		{ASIN: "ADULT1", Title: "Erwachsenenbuch"},
	}
	items := api.buildResumeItems(10)
	if len(items) != 2 {
		t.Fatalf("resume list returned %d items, want only the 2 configured Audible books: %#v", len(items), items)
	}
	got := map[string]bool{}
	for _, item := range items {
		if item.ResumeTarget != nil {
			got[item.ResumeTarget.MediaID] = true
		}
	}
	if !got["KID1"] || !got["KID2"] || got["ADULT1"] {
		t.Fatalf("unexpected Audible resume filter result: %#v", got)
	}
}

func TestResumeListIncludesShortStartedMediaUpToLimit(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "recent", Labels: map[string]string{"de": "Zuletzt gespielt"},
		Rows: []store.Row{{ID: "recent-row", Labels: map[string]string{"de": "Fortsetzen"}, Provider: "resume-list", SourceType: "limit", SourceRef: "10"}},
	}}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"a", "b", "c", "d", "e", "f"} {
		if err = db.SaveProgress(store.Progress{
			Provider: "spotify", MediaID: "spotify:track:" + id,
			ContextID: "spotify:album:" + id, PositionMS: int64(500 + i*500),
			DurationMS: 180000, Title: "Track " + id, ContextTitle: "Album " + id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 {
		t.Fatalf("unexpected home shape: %#v", home)
	}
	items := home.Categories[0].Rows[0].Items
	if len(items) != 6 {
		t.Fatalf("resume list returned %d items, want 6: %#v", len(items), items)
	}
}

func TestSpotifyResumeRepairsMismatchedCachedAlbumContext(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetSpotifyCache("album-tracks", "wrong", `[{"id":"other","uri":"spotify:track:other"}]`, 1*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = db.SetSpotifyCache("album-tracks", "right", `[{"id":"t1","uri":"spotify:track:t1"}]`, 1*time.Hour); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	progress := store.Progress{
		Provider: "spotify", MediaID: "spotify:track:t1",
		ContextID: "spotify:album:wrong", PositionMS: 2000, DurationMS: 100000,
		Title: "Track", ContextTitle: "Right Album",
	}
	item, ok := api.spotifyResumeItem(progress)
	if !ok || item.ResumeTarget == nil {
		t.Fatalf("resume item missing: %#v", item)
	}
	if item.ResumeTarget.ContextID != "spotify:album:right" {
		t.Fatalf("context was not repaired: %#v", item.ResumeTarget)
	}
}

func TestResumeDeduplicatesAfterSpotifyContextRepair(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetSpotifyCache("album-tracks", "album-a", `[{"id":"a","uri":"spotify:track:a"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = db.SetSpotifyCache("album-tracks", "album-b", `[{"id":"b","uri":"spotify:track:b"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = db.SetSpotifyCache("album-tracks", "wrong", `[{"id":"x","uri":"spotify:track:x"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, id := range []string{"a", "b"} {
		if err = db.SaveProgress(store.Progress{
			Provider: "spotify", MediaID: "spotify:track:" + id,
			ContextID: "spotify:album:wrong", PositionMS: 2000, DurationMS: 100000,
			Title: "Track " + id, ContextTitle: "Album " + id,
			UpdatedAt: now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	items := api.buildResumeItems(10)
	if len(items) != 2 {
		t.Fatalf("repaired contexts were deduplicated too early: %#v", items)
	}
	got := map[string]bool{}
	for _, item := range items {
		if item.ResumeTarget != nil {
			got[item.ResumeTarget.ContextID] = true
		}
	}
	if !got["spotify:album:album-a"] || !got["spotify:album:album-b"] {
		t.Fatalf("unexpected repaired contexts: %#v", got)
	}
}

func TestPodcastResumeListAndEndpoint(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss><channel><title>Resume Cast</title><item><title>Episode Resume</title><guid>resume-ep</guid><pubDate>Mon, 28 Sep 2026 08:00:00 GMT</pubDate><enclosure url="https://cdn.example.com/resume.mp3" type="audio/mpeg"/></item></channel></rss>`))
	}))
	defer upstream.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feed, err := podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour).FetchFresh(context.Background(), upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	ep := feed.Episodes[0]
	if err = db.SaveProgress(store.Progress{
		Provider: "podcast", MediaID: ep.ID, ContextID: upstream.URL,
		PositionMS: 65000, DurationMS: 600000, Title: ep.Title,
		ContextTitle: feed.Title, Cover: "https://example.com/podcast.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	api := &API{
		Store: db, Player: testPlayer(t),
		Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour),
	}
	item, ok := api.podcastResumeItem(store.Progress{
		Provider: "podcast", MediaID: ep.ID, ContextID: upstream.URL,
		PositionMS: 65000, DurationMS: 600000, Title: ep.Title,
		ContextTitle: feed.Title, Cover: "https://example.com/podcast.jpg",
		UpdatedAt: time.Now().UTC(),
	})
	if !ok || item.ResumeTarget == nil || item.Provider != "podcast" || item.Title != "Episode Resume" {
		t.Fatalf("unexpected podcast resume item: %#v", item)
	}
	body := `{"provider":"podcast","media_id":"` + ep.ID + `","context_id":"` + upstream.URL + `","position_ms":65000}`
	rec := ttsRequest(t, api.Handler(), http.MethodPost, "/api/resume", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("podcast resume status=%d body=%s", rec.Code, rec.Body.String())
	}
	status := api.Player.Status()
	if status.State != "playing" || status.Folder != "Resume Cast" || len(status.Queue) != 1 || status.Queue[0].Provider != "podcast" {
		t.Fatalf("unexpected podcast resume status: %#v", status)
	}
}

func TestSpotifyShowEpisodeResumeRestoresShowContext(t *testing.T) {
	var playBody map[string]any
	var seekBody map[string]any
	live := `{"username":"u","device_id":"d","play_origin":"mupibox","stopped":false,"paused":false,"buffering":false,"volume":30,"volume_steps":100,"track":{"uri":"spotify:episode:e2","name":"Folge 2","artist_names":[],"album_name":"MuPi Podcast","album_cover_url":"","position":42000,"duration":300000}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/player/play":
			_ = json.NewDecoder(r.Body).Decode(&playBody)
			w.WriteHeader(http.StatusNoContent)
		case "/player/seek":
			_ = json.NewDecoder(r.Body).Decode(&seekBody)
			w.WriteHeader(http.StatusNoContent)
		case "/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(live))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db, Spotify: spotify.NewManager(upstream.URL)}
	body := `{"provider":"spotify","account_id":"u","media_id":"spotify:episode:e2","context_id":"spotify:show:show1","position_ms":42000}`
	rec := ttsRequest(t, api.Handler(), http.MethodPost, "/api/resume", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume status=%d body=%s", rec.Code, rec.Body.String())
	}
	if playBody["uri"] != "spotify:show:show1" || playBody["skip_to_uri"] != "spotify:episode:e2" {
		t.Fatalf("unexpected Show resume play body: %#v", playBody)
	}
	if got := int64(seekBody["position"].(float64)); got != 42000 {
		t.Fatalf("seek position=%d, want 42000", got)
	}
	progress, found, err := db.LoadProgress("spotify", "u", "spotify:episode:e2")
	if err != nil || !found || progress.ContextID != "spotify:show:show1" || progress.ContextTitle != "MuPi Podcast" {
		t.Fatalf("Show episode progress lost its Show context: %#v found=%v err=%v", progress, found, err)
	}
}

func TestSpotifySoloistResumeAlbumTrackIsKnownFromCache(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw := `[{"uri":"spotify:track:a"},{"uri":"spotify:track:b"},{"uri":"spotify:track:c"}]`
	if err := db.SetSpotifyCache("album-tracks", "album3", raw, time.Hour); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	index, err := api.spotifyCachedAlbumResumeIndex("spotify:album:album3", "spotify:track:b")
	if err != nil || index != 1 {
		t.Fatalf("cached chapter index: %d error %v", index, err)
	}
	_, err = api.spotifyCachedAlbumResumeIndex("spotify:album:album3", "spotify:track:missing")
	if err == nil {
		t.Fatal("unknown album track must not be guessed")
	}
}

// FINDING-005 for Spotify: an accidental category tap on an album with an
// older unfinished checkpoint does not bury it in "Zuletzt gehört".
func TestSpotifyFreshAlbumStartHoldsOlderCheckpoint(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	old := store.Progress{Provider: "spotify", AccountID: "kid", MediaID: "spotify:track:t7", ContextID: "spotify:album:a1", PositionMS: 750_000, DurationMS: 1_500_000, Title: "Kapitel 7"}
	if err := db.SaveProgress(old); err != nil {
		t.Fatal(err)
	}
	api.beginSpotifyProgressContextSwitch("spotify:album:a1", "", spotify.Status{})
	api.armSpotifyProgressHold("spotify:album:a1", "kid")
	status := func(uri string, positionMS int64) spotify.Status {
		return spotify.Status{Connected: true, Username: "kid", PlayOrigin: "mupibox", Track: &spotify.Track{
			URI: uri, Name: uri, AlbumName: "Album", PositionMS: positionMS, DurationMS: 1_500_000,
		}}
	}
	api.observeSpotifyProgress(status("spotify:track:t1", 30_000), true)
	items, err := db.ListRecentProgress(10)
	if err != nil || len(items) != 1 || items[0].MediaID != "spotify:track:t7" {
		t.Fatalf("held start buried the older checkpoint: %+v err=%v", items, err)
	}
	// Real listening (2 min) is recorded after all.
	api.observeSpotifyProgress(status("spotify:track:t1", core.FreshStartHoldMS+1000), true)
	items, _ = db.ListRecentProgress(10)
	if len(items) == 0 || items[0].MediaID != "spotify:track:t1" {
		t.Fatalf("listening past the hold was not saved: %+v", items)
	}
}

func TestSpotifyHoldEndsWhenTrackIsSkipped(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	if err := db.SaveProgress(store.Progress{Provider: "spotify", AccountID: "kid", MediaID: "spotify:track:t7", ContextID: "spotify:album:a1", PositionMS: 750_000, DurationMS: 1_500_000}); err != nil {
		t.Fatal(err)
	}
	api.beginSpotifyProgressContextSwitch("spotify:album:a1", "", spotify.Status{})
	api.armSpotifyProgressHold("spotify:album:a1", "kid")
	status := func(uri string, positionMS int64) spotify.Status {
		return spotify.Status{Connected: true, Username: "kid", PlayOrigin: "mupibox", Track: &spotify.Track{URI: uri, Name: uri, PositionMS: positionMS, DurationMS: 1_500_000}}
	}
	api.observeSpotifyProgress(status("spotify:track:t1", 20_000), true)
	api.observeSpotifyProgress(status("spotify:track:t2", 15_000), true) // user skipped
	if _, found, _ := db.LoadProgress("spotify", "kid", "spotify:track:t1"); found {
		t.Fatal("track skipped within the hold was recorded")
	}
	if p, found, _ := db.LoadProgress("spotify", "kid", "spotify:track:t2"); !found || p.PositionMS != 15_000 {
		t.Fatalf("after the skip saving must be normal again: %+v found=%t", p, found)
	}
}

func TestSpotifyAlbumResumeReloadsMissingOrIncompleteCache(t *testing.T) {
	for _, initial := range []string{"", `[{"uri":"spotify:track:a"}]`} {
		t.Run(initial, func(t *testing.T) {
			mux := http.NewServeMux()
			var requests atomic.Int32
			mux.HandleFunc("GET /albums/album3/tracks", func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				_, _ = w.Write([]byte(`{"items":[{"id":"a","uri":"spotify:track:a"},{"id":"b","uri":"spotify:track:b"}],"next":null}`))
			})
			api, db := spotifyContentTestAPI(t, mux)
			if initial != "" {
				if err := db.SetSpotifyCache("album-tracks", "album3", initial, time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				index, err := api.spotifyAlbumResumeIndex(context.Background(), "spotify:album:album3", "spotify:track:b")
				if err != nil || index != 1 {
					t.Fatalf("chapter index=%d err=%v", index, err)
				}
			}
			if got := requests.Load(); got != 1 {
				t.Fatalf("expected one metadata request, got %d", got)
			}
		})
	}
}

func TestSpotifyAlbumResumeDoesNotGuessMissingChapterAfterReload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /albums/album3/tracks", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"a","uri":"spotify:track:a"}],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	index, err := api.spotifyAlbumResumeIndex(context.Background(), "spotify:album:album3", "spotify:track:missing")
	if err == nil || index != -1 {
		t.Fatalf("unknown chapter index=%d err=%v", index, err)
	}
}
