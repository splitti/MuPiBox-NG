package spotify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// The Spotify Web API serves playlist items in pages of 50. A 100-track
// Embed result is NOT the maximum playlist length.
func TestPlaylistPagination150340600And1001(t *testing.T) {
	for _, total := range []int{150, 340, 600, 1001} {
		t.Run(strconv.Itoa(total), func(t *testing.T) {
			requests := 0
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/playlists/p1/items" {
					http.Error(w, "bad path", 400)
					return
				}
				requests++
				off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
				if r.URL.Query().Get("limit") != "50" {
					http.Error(w, "wrong limit", 400)
					return
				}
				fmt.Fprint(w, `{"items":[`)
				end := off + 50
				if end > total {
					end = total
				}
				for i := off; i < end; i++ {
					if i > off {
						fmt.Fprint(w, ",")
					}
					fmt.Fprintf(w, `{"item":{"id":"track%d","name":"Track %d"}}`, i, i)
				}
				fmt.Fprint(w, `],"next":`)
				if end < total {
					fmt.Fprintf(w, "%q", fmt.Sprintf("%s/v1/playlists/p1/items?limit=50&offset=%d", server.URL, end))
				} else {
					fmt.Fprint(w, "null")
				}
				fmt.Fprint(w, "}")
			}))
			defer server.Close()
			patchWebAPIBase(t, server.URL+"/v1")
			c := NewWebAPIClient(staticToken)
			c.SetSpacing(time.Millisecond, time.Millisecond)
			c.limits = Limits{PerWindow: 1000, PerHour: 1000, PerDay: 5000, BackgroundGapMS: 500, PreloadGapMS: 300}
			tracks, complete, err := c.GetPlaylistTracksDetailed(context.Background(), "p1")
			if err != nil {
				t.Fatal(err)
			}
			want := total
			if want > 1000 {
				want = 1000
			}
			if len(tracks) != want || complete != (total <= 1000) {
				t.Fatalf("total %d got %d complete %t", total, len(tracks), complete)
			}
			wantCalls := (want + 49) / 50
			if requests != wantCalls {
				t.Fatalf("expected %d requests, got %d", wantCalls, requests)
			}
			if tracks[want-1].ID != fmt.Sprintf("track%d", want-1) {
				t.Fatalf("last item incorrect: %+v", tracks[want-1])
			}
		})
	}
}

func TestPlaylistPaginationFailureNeverReturnsPartial(t *testing.T) {
	calls := 0
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 2 {
			http.Error(w, "unavailable", 502)
			return
		}
		fmt.Fprint(w, `{"items":[`)
		for i := 0; i < 50; i++ {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"item":{"id":"t%d","name":"Track"}}`, i)
		}
		fmt.Fprintf(w, `],"next":%q}`, server.URL+"/v1/playlists/p1/items?limit=50&offset=50")
	}))
	defer server.Close()
	patchWebAPIBase(t, server.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	tracks, complete, err := c.GetPlaylistTracksDetailed(context.Background(), "p1")
	if err == nil || len(tracks) > 0 || complete {
		t.Fatalf("failed second page must not be cached: %d %t %v", len(tracks), complete, err)
	}
}

func TestPlaylistPreviewUsesOnlyTwoPages(t *testing.T) {
	calls := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		fmt.Fprint(w, `{"items":[`)
		for i := offset; i < offset+50; i++ {
			if i > offset {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"item":{"id":"t%d","name":"Track"}}`, i)
		}
		fmt.Fprintf(w, `],"next":%q}`, fmt.Sprintf("%s/v1/playlists/p1/items?limit=50&offset=%d", srv.URL, offset+50))
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	client := NewWebAPIClient(staticToken) // real production limit of 10/30s
	client.SetSpacing(time.Millisecond, time.Millisecond)
	preview, complete, err := client.GetPlaylistTracksDetailed(WithPlaylistPreview(context.Background()), "p1")
	if err != nil || complete || len(preview) != 100 || calls != 2 || client.Usage().Window != 2 {
		t.Fatalf("preview exceeded quota: length=%d complete=%v calls=%d window=%d err=%v", len(preview), complete, calls, client.Usage().Window, err)
	}
}

func TestSpotifyWebAPI403PreservesStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "restricted", http.StatusForbidden)
	}))
	defer srv.Close()
	c := NewWebAPIClientWithBaseURL(staticToken, srv.URL)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	_, _, err := c.GetPlaylistTracksDetailed(context.Background(), "public")
	if err == nil || !IsPlaylistAccessForbidden(err) {
		t.Fatalf("403 should be distinguishable from a temporary Spotify failure: %v", err)
	}
}
