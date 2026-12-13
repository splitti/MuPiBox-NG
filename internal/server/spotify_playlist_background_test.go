package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
)

// A Soloist setup without go-librespot returns the embed's first 100
// immediately and then upgrades its cached list in the background. The
// second UI read comes from cache and makes no additional Spotify requests.
func TestPlaylistBackgroundCompletionUpgrades150WithoutRepeatedUIFetches(t *testing.T) {
	var requests atomic.Int64
	var apiServer *httptest.Server
	apiServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/playlists/pl150/items" {
			http.Error(w, "unknown resource", 404)
			return
		}
		requests.Add(1)
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		fmt.Fprint(w, `{"items":[`)
		end := offset + 50
		if end > 150 {
			end = 150
		}
		for i := offset; i < end; i++ {
			if i > offset {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"item":{"id":"t%d","name":"Title %d"}}`, i, i)
		}
		fmt.Fprint(w, `],"next":`)
		if end < 150 {
			fmt.Fprintf(w, "%q", fmt.Sprintf("%s/v1/playlists/pl150/items?limit=50&offset=%d", apiServer.URL, end))
		} else {
			fmt.Fprint(w, "null")
		}
		fmt.Fprint(w, "}")
	}))
	defer apiServer.Close()
	mux := http.NewServeMux()
	api, _ := spotifyContentTestAPI(t, mux)
	api.SpotifyWebAPI = spotify.NewWebAPIClientWithBaseURL(
		func(ctx context.Context) (string, error) { return "test", nil }, apiServer.URL+"/v1",
	)
	api.SpotifyWebAPI.SetSpacing(time.Millisecond, time.Millisecond)
	embedItems := make([]string, 100)
	for i := 0; i < 100; i++ {
		embedItems[i] = fmt.Sprintf(`{"uri":"spotify:track:t%d","title":"Title %d","duration":1000}`, i, i)
	}
	html := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"type":"playlist","id":"pl150","uri":"spotify:playlist:pl150","name":"Long playlist","trackList":[` + strings.Join(embedItems, ",") + `]}}}}}}</script>`
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(html))
	}))
	defer embed.Close()
	api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(embed.URL)
	api.SpotifyEmbed.SetSpacing(time.Millisecond, time.Millisecond)
	first, err := api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl150")
	if err != nil || first.Complete || len(first.Items) != 100 {
		t.Fatalf("first browse should return partial immediately: %d complete %t %v", len(first.Items), first.Complete, err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		api.bg.mu.Lock()
		pending := len(api.bg.tasks)
		api.bg.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background completion timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	completed, err := api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl150")
	if err != nil || !completed.Complete || len(completed.Items) != 150 {
		t.Fatalf("background completion failed: %d complete %t %v", len(completed.Items), completed.Complete, err)
	}
	if requests.Load() != 3 {
		t.Fatalf("expected exactly three API pages, got %d", requests.Load())
	}
	for i := 0; i < 3; i++ {
		result, err := api.spotifyChildren(context.Background(), spotify.ResourcePlaylist, "pl150")
		if err != nil || len(result.Items) != 150 {
			t.Fatal("cached result lost")
		}
	}
	if requests.Load() != 3 {
		t.Fatal("UI polling caused extra Spotify API requests")
	}
}
