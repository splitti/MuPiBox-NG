package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func homeCacheTestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	api, db := radioTestAPI(t)
	api.ArtworkCache = artwork.New(t.TempDir())
	nav := store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"},
		Rows: []store.Row{{ID: "radio-row", Labels: map[string]string{"de": "Radio"}, Provider: "radio"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err != nil {
		t.Fatal(err)
	}
	return api, db
}

func TestHomeAnswers304WhileUnchanged(t *testing.T) {
	api, _ := homeCacheTestAPI(t)
	h := api.Handler()
	first := ttsRequest(t, h, http.MethodGet, "/api/home", "")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || !strings.Contains(first.Body.String(), "WDR 2") {
		t.Fatalf("first: status=%d etag=%q body=%s", first.Code, etag, first.Body.String())
	}
	if got := first.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type=%q", got)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/home", nil)
	r.Header.Set("If-None-Match", etag)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatalf("conditional: status=%d etag=%q body=%q", w.Code, w.Header().Get("ETag"), w.Body.String())
	}
	r = httptest.NewRequest(http.MethodGet, "/api/home", nil)
	r.Header.Set("If-None-Match", `"stale"`)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), first.Body.Bytes()) {
		t.Fatalf("stale ETag: status=%d", w.Code)
	}
}

func TestHomeBodyMatchesTheUncachedEncoding(t *testing.T) {
	api, _ := homeCacheTestAPI(t)
	body, _, err := api.homeResponse(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.NewEncoder(&want).Encode(api.Home()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, want.Bytes()) {
		t.Fatalf("cached body differs from jsonResponse(Home())\n got: %s\nwant: %s", body, want.Bytes())
	}
}

func TestHomeCacheRebuildsOnlyWhenAnInputChanges(t *testing.T) {
	api, db := homeCacheTestAPI(t)
	now := time.Now()
	build := func(at time.Time) string {
		t.Helper()
		body, _, err := api.homeResponse(at)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	expectBuilds := func(step string, want int) {
		t.Helper()
		if api.homeCache.builds != want {
			t.Fatalf("%s: %d builds, want %d", step, api.homeCache.builds, want)
		}
	}

	build(now)
	build(now.Add(time.Second))
	build(now.Add(homeCacheMaxAge - time.Second))
	expectBuilds("unchanged polls", 1)

	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "1live", DisplayName: "1LIVE", StreamURL: "http://stream.example/1live"}); err != nil {
		t.Fatal(err)
	}
	if body := build(now.Add(2 * time.Second)); !strings.Contains(body, "1LIVE") {
		t.Fatalf("new station missing right after the write: %s", body)
	}
	expectBuilds("database write", 2)

	if _, err := api.ArtworkCache.Put("user-media:test:x", []byte("img"), "image/png"); err != nil {
		t.Fatal(err)
	}
	build(now.Add(3 * time.Second))
	expectBuilds("cover stored", 3)

	api.libraryMu.Lock()
	api.Library = &library.Library{}
	api.libraryMu.Unlock()
	build(now.Add(4 * time.Second))
	expectBuilds("library rescan", 4)

	build(now.Add(4*time.Second + homeCacheMaxAge))
	expectBuilds("max age", 5)
	build(now.Add(3 * time.Second))
	expectBuilds("clock moved backwards", 6)
}

func TestETagMatches(t *testing.T) {
	etag := `"abc"`
	for header, want := range map[string]bool{
		`"abc"`:          true,
		`W/"abc"`:        true,
		`"x", "abc"`:     true,
		`*`:              true,
		``:               false,
		`"abd"`:          false,
		`abc`:            false,
		` , "x"`:         false,
		`"x",W/"abc" , `: true,
	} {
		if got := etagMatches(header, etag); got != want {
			t.Errorf("etagMatches(%q) = %v, want %v", header, got, want)
		}
	}
}

// FINDING-016: bookkeeping written during playback (checkpoints every 10 s,
// battery samples, Spotify request counters, Audible sync state) no longer
// rebuilds Home; the Resume row follows within homeCacheMaxAge.
func TestHomeCacheIgnoresPlaybackBookkeeping(t *testing.T) {
	api, db := homeCacheTestAPI(t)
	now := time.Now()
	if _, _, err := api.homeResponse(now); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		if err := db.SaveProgress(store.Progress{Provider: "podcast", MediaID: "ep1", ContextID: "feed", PositionMS: int64(i) * 10_000, DurationMS: 3_600_000, Title: "Folge"}); err != nil {
			t.Fatal(err)
		}
		percent := 80
		if err := db.RecordBatterySample(store.BatterySample{Timestamp: now.Add(time.Duration(i) * time.Minute), Percent: &percent}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetSpotifyCacheQuiet("ratelimit", "usage", fmt.Sprintf(`{"n":%d}`, i), time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := db.SetAudibleCloudPosition("B0HOMECACHE", int64(i)*1000); err != nil {
			t.Fatal(err)
		}
		if _, _, err := api.homeResponse(now.Add(time.Duration(i) * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if api.homeCache.builds != 1 {
		t.Fatalf("playback bookkeeping rebuilt Home %d times", api.homeCache.builds-1)
	}
	body, _, err := api.homeResponse(now.Add(homeCacheMaxAge + time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if api.homeCache.builds != 2 {
		t.Fatalf("max age must still refresh the Resume row: %d builds", api.homeCache.builds)
	}
	_ = body
}
