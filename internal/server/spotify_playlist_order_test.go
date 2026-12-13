package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func spotifyPlaylistOrderFixture(t *testing.T, sortMode string, denyMetadata bool) (*API, *int, *[][]string) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "row", ProviderType: "playlist", ProviderID: "p", ProviderName: "Our list",
		ProviderURI: "spotify:playlist:p", PlaybackSort: sortMode,
	})
	if err != nil {
		t.Fatal(err)
	}
	localCalls := new(int)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte("{\"username\":\"u\",\"device_id\":\"box\",\"play_origin\":\"go-librespot\",\"stopped\":false,\"paused\":false,\"volume\":30}"))
			return
		}
		*localCalls++
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(local.Close)
	webCalls := new([][]string)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/playlists/p/items":
			if denyMetadata {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{
				map[string]any{"added_at": "2026-01-01T00:00:00Z", "item": map[string]any{"id": "a", "uri": "spotify:track:a"}},
				map[string]any{"added_at": "2026-03-01T00:00:00Z", "item": map[string]any{"id": "c", "uri": "spotify:track:c"}},
				map[string]any{"added_at": "2026-02-01T00:00:00Z", "item": map[string]any{"id": "b", "uri": "spotify:track:b"}},
			}, "next": nil})
		case r.Method == "GET" && r.URL.Path == "/v1/me/player/devices":
			_ = json.NewEncoder(w).Encode(map[string]any{"devices": []any{
				map[string]any{"id": "someones-phone", "name": "Phone", "is_active": true},
				map[string]any{"id": "box-device", "name": "KitchenBox", "is_active": false},
			}})
		case r.Method == "PUT" && r.URL.Path == "/v1/me/player/play":
			if r.URL.Query().Get("device_id") != "box-device" {
				t.Errorf("playback would hijack wrong device: %s", r.URL.RawQuery)
			}
			var v struct{ URIs []string }
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Error(err)
			}
			*webCalls = append(*webCalls, v.URIs)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Web API %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(web.Close)
	apiClient := spotify.NewWebAPIClientWithBaseURL(func(context.Context) (string, error) { return "token", nil }, web.URL+"/v1")
	apiClient.SetSpacing(0, 0)
	return &API{
		Store: db, Spotify: spotify.NewManager(local.URL), SpotifyWebAPI: apiClient, SpotifyDeviceName: "KitchenBox",
	}, localCalls, webCalls
}

func TestSortedSpotifyPlaylistPlaybackOrderAndDevice(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"added_desc", []string{"spotify:track:c", "spotify:track:b", "spotify:track:a"}},
		{"added_asc", []string{"spotify:track:a", "spotify:track:b", "spotify:track:c"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			a, localCalls, webCalls := spotifyPlaylistOrderFixture(t, tc.mode, false)
			if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "spotify-playlist", URI: "spotify:playlist:p"}); err != nil {
				t.Fatal(err)
			}
			if *localCalls != 0 {
				t.Fatalf("native playlist player launched %d times", *localCalls)
			}
			if len(*webCalls) != 1 || !reflect.DeepEqual((*webCalls)[0], tc.want) {
				t.Fatalf("wrong ordered playback: %v", *webCalls)
			}
		})
	}
}

func TestSortedSpotifyPlaylistMissingMetadataFailsWithoutWrongPlayback(t *testing.T) {
	a, localCalls, webCalls := spotifyPlaylistOrderFixture(t, "added_desc", true)
	err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "spotify-playlist", URI: "spotify:playlist:p"})
	if err == nil || !strings.Contains(err.Error(), "requires an owned or collaborative playlist") {
		t.Fatalf("expected explicit metadata error, got %v", err)
	}
	if *localCalls != 0 || len(*webCalls) != 0 {
		t.Fatal("failed date sort silently played native ordering")
	}
}

func TestSortedSpotifyPlaylistSeekStartsAtChosenTrack(t *testing.T) {
	a, _, webCalls := spotifyPlaylistOrderFixture(t, "added_desc", false)
	err := a.playSpotifyContext(context.Background(), a.Spotify.Client(), "spotify:playlist:p", "spotify:track:b")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"spotify:track:b", "spotify:track:a"}
	if len(*webCalls) != 1 || !reflect.DeepEqual((*webCalls)[0], want) {
		t.Fatalf("unexpected seek result: %v", *webCalls)
	}
}

func TestSpotifyPlaylistPlaybackSortAdminUpdate(t *testing.T) {
	a, _, _ := spotifyPlaylistOrderFixture(t, "spotify", false)
	id := "spotify-playlist-p"
	changed := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/spotify/content/"+id, "{\"playback_sort\":\"added_desc\"}")
	if changed.Code != http.StatusOK {
		t.Fatalf("%d: %s", changed.Code, changed.Body.String())
	}
	item, ok, err := a.Store.GetSpotifyContentItemByID(id)
	if err != nil || !ok || item.PlaybackSort != "added_desc" || item.DisplayName != "Our list" {
		t.Fatalf("update clobbered another field: %+v, %v", item, err)
	}
	invalid := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/spotify/content/"+id, "{\"playback_sort\":\"random\"}")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid sort accepted: %d", invalid.Code)
	}
}
