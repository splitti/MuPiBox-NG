package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// spotifyPrefetchTestAPI combines spotifyContentTestAPI's Spotify Web API
// wiring with a TTS manager (fakeTTSEngine, so the worker drains jobs
// instantly instead of needing real Piper) and an artwork.Cache, all bound
// to the SAME store -- everything prefetchArtistAlbums touches.
// newTTSTestAPIWithCacheDir is not reused here because it creates its own,
// separate in-memory store; TTSManager, Store and the installed voice must
// all agree on one database for SwitchLanguage/EnsureText to see each
// other's writes.
func spotifyPrefetchTestAPI(t *testing.T, mux *http.ServeMux) (api *API, db *store.Store, artworkDir string) {
	t.Helper()
	spotifyAPI, spotifyDB := spotifyContentTestAPI(t, mux)
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", TTS: store.TTSSettings{Language: "de", BackgroundCPUPercent: 30}, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}
	if _, err := spotifyDB.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	artworkDir = t.TempDir()
	manager := tts.NewManager(spotifyDB, &fakeTTSEngine{}, t.TempDir(), nil, nil)
	manager.Start()
	t.Cleanup(manager.Stop)
	spotifyAPI.TTSManager = manager
	spotifyAPI.ArtworkCache = &artwork.Cache{Dir: artworkDir, Client: &http.Client{Timeout: 5 * time.Second}}
	installTestVoice(t, spotifyDB, "de-voice", "de-DE")
	if w := ttsRequest(t, spotifyAPI.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable tts failed: %d %s", w.Code, w.Body.String())
	}
	return spotifyAPI, spotifyDB, artworkDir
}

// TestArtistOpenPrefetchesAlbumTTSAndCovers covers NAV10 acceptance §3/§4:
// opening a Spotify artist must proactively register LOW-priority TTS for
// every child album and cache every album's cover in the background --
// not leave that entirely undone until each album happens to be tapped.
func TestArtistOpenPrefetchesAlbumTTSAndCovers(t *testing.T) {
	const albumCount = 12

	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	t.Cleanup(coverSrv.Close)

	mux := http.NewServeMux()
	mux.HandleFunc("/artists/legoninjago/albums", func(w http.ResponseWriter, r *http.Request) {
		items := ""
		for i := 0; i < albumCount; i++ {
			if i > 0 {
				items += ","
			}
			items += fmt.Sprintf(`{"id":"album-%d","name":"Folge %d","release_date":"2020-01-01","album_type":"album","images":[{"url":"%s/%d.jpg","width":300}]}`, i, i, coverSrv.URL, i)
		}
		_, _ = w.Write([]byte(`{"items":[` + items + `],"next":null}`))
	})
	api, db, artworkDir := spotifyPrefetchTestAPI(t, mux)

	gen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("expected a current tts generation: ok=%v err=%v", ok, err)
	}

	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/artist/legoninjago/children", "")
	if w.Code != 200 {
		t.Fatalf("children request failed: %d %s", w.Code, w.Body.String())
	}

	// Covers: prefetchArtistAlbums runs in the background (runBackground),
	// so poll for the cached files to appear instead of assuming they are
	// already there once the (synchronous) children response returns.
	waitForCondition(t, 3*time.Second, func() bool {
		entries, _ := os.ReadDir(artworkDir)
		return len(entries) >= albumCount
	})

	// TTS: fakeTTSEngine + the started worker drain the queue almost
	// immediately, so every album title job should reach Done.
	waitForCondition(t, 3*time.Second, func() bool {
		counts, err := db.CountTTSJobs(gen.ID)
		return err == nil && counts.Done >= albumCount
	})
}

// TestArtistOpenPrefetchIsIdempotentOnRepeatedOpen covers the "no periodic
// refresh job, refresh occurs when the artist is opened, already-cached
// speech/artwork must not be regenerated unnecessarily" requirement:
// opening the same artist twice must not download each cover a second
// time.
func TestArtistOpenPrefetchIsIdempotentOnRepeatedOpen(t *testing.T) {
	const albumCount = 5
	var coverRequests atomic.Int64
	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coverRequests.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	t.Cleanup(coverSrv.Close)

	mux := http.NewServeMux()
	mux.HandleFunc("/artists/legoninjago/albums", func(w http.ResponseWriter, r *http.Request) {
		items := ""
		for i := 0; i < albumCount; i++ {
			if i > 0 {
				items += ","
			}
			items += fmt.Sprintf(`{"id":"album-%d","name":"Folge %d","release_date":"2020-01-01","album_type":"album","images":[{"url":"%s/%d.jpg","width":300}]}`, i, i, coverSrv.URL, i)
		}
		_, _ = w.Write([]byte(`{"items":[` + items + `],"next":null}`))
	})
	api, _, artworkDir := spotifyPrefetchTestAPI(t, mux)

	for i := 0; i < 2; i++ {
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/artist/legoninjago/children", "")
		if w.Code != 200 {
			t.Fatalf("children request %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}
	waitForCondition(t, 3*time.Second, func() bool {
		entries, _ := os.ReadDir(artworkDir)
		return len(entries) >= albumCount
	})
	// Give the second open's background prefetch a moment to have made any
	// (undesired) redundant requests, since there is nothing else to poll
	// for here -- a short fixed wait is acceptable for a negative
	// assertion like this one.
	time.Sleep(200 * time.Millisecond)
	if got := coverRequests.Load(); got != albumCount {
		t.Fatalf("expected exactly %d cover downloads (one per album, no redundant refetch on the second open), got %d", albumCount, got)
	}
}

// A 429 from the Web API must reach the touch UI as HTTP 429 + Retry-After
// (not a generic 502), and once the window is open the API must not be
// contacted again for further requests.
func TestSpotifyChildrenRateLimitedIs429AndStopsRequests(t *testing.T) {
	calls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/artists/limited/albums", func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "7200")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	api, _, _ := spotifyPrefetchTestAPI(t, mux)
	for i := 0; i < 3; i++ {
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/artist/limited/children", "")
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("request %d: expected 429, got %d %s", i, w.Code, w.Body.String())
		}
		if w.Header().Get("Retry-After") == "" {
			t.Fatalf("request %d: missing Retry-After header", i)
		}
	}
	if calls != 1 {
		t.Fatalf("expected exactly one upstream call before the block, got %d", calls)
	}
}
