package spotify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSmartSyncSpotifyCompletePages(t *testing.T) {
	fail := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me":
			fmt.Fprint(w, `{"id":"test-account"}`)
		case "/v1/me/playlists":
			if r.URL.Query().Get("offset") == "50" {
				fmt.Fprint(w, `{"items":[{"id":"p2","name":"MuPiBox Two"}],"next":null}`)
				return
			}
			fmt.Fprintf(w, `{"items":[{"id":"p1","name":"MuPiBox One"}],"next":%q}`, srv.URL+"/v1/me/playlists?offset=50&limit=50")
		case "/v1/playlists/p1/items":
			if r.URL.Query().Get("offset") == "50" {
				if fail {
					fmt.Fprint(w, `{"items":[{"item":null}],"next":null}`)
					return
				}
				fmt.Fprint(w, `{"items":[{"item":{"type":"track","album":{"id":"a1","name":"Album One"}}},{"item":{"type":"track","album":{"id":"a2","name":"Album Two"}}}],"next":null}`)
				return
			}
			fmt.Fprintf(w, `{"items":[{"item":{"type":"track","album":{"id":"a1","name":"Album One"}}}],"next":%q}`, srv.URL+"/v1/playlists/p1/items?offset=50&limit=50")
		default:
			http.Error(w, "bad path", 400)
		}
	}))
	defer srv.Close()
	patchWebAPIBase(t, srv.URL+"/v1")
	c := NewWebAPIClient(staticToken)
	c.SetSpacing(time.Millisecond, time.Millisecond)
	c.limits = Limits{PerWindow: 1000, PerHour: 1000, PerDay: 5000, BackgroundGapMS: 500, PreloadGapMS: 300}
	ctx := context.Background()
	id, e := c.SyncAccountID(ctx)
	if e != nil || id != "test-account" {
		t.Fatal(id, e)
	}
	lists, e := c.ListSyncPlaylists(ctx)
	if e != nil || len(lists) != 2 {
		t.Fatal(lists, e)
	}
	albums, n, e := c.SyncPlaylistAlbums(ctx, "p1")
	if e != nil || len(albums) != 2 || n != 3 {
		t.Fatal(albums, n, e)
	}
	fail = true
	albums, n, e = c.SyncPlaylistAlbums(ctx, "p1")
	if e == nil || albums != nil || n != 0 {
		t.Fatal("partial import", albums, n, e)
	}
}
