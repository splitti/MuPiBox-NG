package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/artwork"
	ardsoundsprovider "mupibox/internal/providers/ardsounds"
)

func TestARDSoundsCoverPersistsAfterRestart(t *testing.T) {
	var requests atomic.Int32
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/artwork" {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("test-artwork"))
			return
		}
		requests.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "items(") {
			t.Errorf("prefetch must not request episodes")
		}
		w.Header().Set("Content-Type", "application/json")
		response, _ := json.Marshal(map[string]any{"data": map[string]any{"show": map[string]any{
			"title": "Big Bäääm", "image": map[string]any{"url1X1": upstream.URL + "/artwork"},
		}}})
		_, _ = w.Write(response)
	}))
	defer upstream.Close()

	fakeNetwork(t, true, "wlan0=192.168.249.110/23")
	root := t.TempDir()
	cache := artwork.New(root)
	cache.Client = upstream.Client()
	showID := "urn:ard:show:f9729e4506b88ae3"
	row := HomeRowConfig{ID: "ard-row", Provider: "ard-sounds", SourceType: "show", SourceRef: showID, Collection: true,
		Labels: map[string]string{"de": "Big Bäääm"}}
	nav := HomeConfig{Categories: []HomeCategoryConfig{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"}, Rows: []HomeRowConfig{row},
	}}}
	provider := ardsoundsprovider.NewClientWithHTTP(upstream.Client())
	provider.Endpoint = upstream.URL
	api := &API{HomeConfig: nav, ArtworkCache: cache, ARDSounds: provider, AllowInsecureArtworkURLs: true,
		System: func() SystemStatus { return SystemStatus{Online: true} }}
	api.internet.Store(internetOnline)
	if cover := api.Home().Categories[0].Rows[0].Items[0].Cover; cover != "" {
		t.Fatalf("uncached show should not block and must start empty: %q", cover)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.StartARDSoundsArtwork(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for api.cachedARDSoundsArtwork(showID) == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cover := api.cachedARDSoundsArtwork(showID)
	if cover == "" || !strings.HasPrefix(cover, "/api/artwork/") {
		t.Fatal("background prefetch did not cache a show cover")
	}
	if requests.Load() != 1 {
		t.Fatalf("expected one metadata-only request, got %d", requests.Load())
	}

	// A fresh backend has an empty in-memory PeekShow but the disk cover remains.
	afterRestart := &API{HomeConfig: nav, ArtworkCache: artwork.New(root),
		ARDSounds: ardsoundsprovider.NewClientWithHTTP(upstream.Client())}
	card := afterRestart.Home().Categories[0].Rows[0].Items[0]
	if card.Cover != cover {
		t.Fatalf("cover disappeared after restart: before=%q after=%q", cover, card.Cover)
	}
}
