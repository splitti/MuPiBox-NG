package spotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSortPlaylistTrackEntriesUsesAddedAtAndPreservesDuplicates(t *testing.T) {
	entries := []PlaylistTrackEntry{
		{Track: CatalogTrack{ID: "a", URI: "spotify:track:a"}, AddedAt: "2026-01-01T08:00:00Z"},
		{Track: CatalogTrack{ID: "b", URI: "spotify:track:b"}, AddedAt: "2026-04-01T08:00:00Z"},
		{Track: CatalogTrack{ID: "a", URI: "spotify:track:a"}, AddedAt: "2026-02-01T08:00:00Z"},
		{Track: CatalogTrack{ID: "x", URI: "spotify:track:x"}, AddedAt: ""},
		{Track: CatalogTrack{ID: "c", URI: "spotify:track:c"}, AddedAt: "2026-04-01T08:00:00Z"},
	}
	cases := []struct {
		mode string
		want []string
	}{
		{"added_desc", []string{"b", "c", "a", "a", "x"}},
		{"added_asc", []string{"a", "a", "b", "c", "x"}},
	}
	for _, tc := range cases {
		tracks, err := SortPlaylistTrackEntries(entries, tc.mode)
		if err != nil {
			t.Fatalf("%s: %v", tc.mode, err)
		}
		got := make([]string, 0, len(tracks))
		for _, track := range tracks {
			got = append(got, track.ID)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.mode, got, tc.want)
		}
	}
	if _, err := SortPlaylistTrackEntries([]PlaylistTrackEntry{{Track: CatalogTrack{ID: "x"}}}, "added_desc"); err == nil {
		t.Fatal("should not silently fake added dates")
	}
	if _, err := SortPlaylistTrackEntries(entries, "garbage"); err == nil {
		t.Fatal("unknown sort mode accepted")
	}
}

func TestGetPlaylistTrackEntriesUsesAddedAtWithPagination(t *testing.T) {
	calls := 0
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/playlists/p/items" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		if !strings.Contains(r.URL.Query().Get("fields"), "added_at") {
			t.Error("missing added_at projection")
		}
		page := map[string]any{"next": nil, "items": []any{map[string]any{"added_at": "2026-03-01T00:00:00Z", "item": map[string]any{"id": "b", "uri": "spotify:track:b"}}}}
		if calls == 1 {
			page["items"] = []any{map[string]any{"added_at": "2026-01-01T00:00:00Z", "track": map[string]any{"id": "a", "uri": "spotify:track:a"}}}
			page["next"] = base + "/v1/playlists/p/items?" + r.URL.Query().Encode() + "&offset=50"
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()
	base = srv.URL
	c := NewWebAPIClientWithBaseURL(staticToken, base+"/v1")
	c.SetSpacing(0, 0)
	entries, err := c.GetPlaylistTrackEntries(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].AddedAt != "2026-01-01T00:00:00Z" || entries[1].Track.ID != "b" || calls != 2 {
		t.Fatalf("wrong entries %+v, calls=%d", entries, calls)
	}
}

func TestStartPlaybackURIsTargetsExactDeviceAndOrder(t *testing.T) {
	got := struct {
		Device string
		URIs   []string
	}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.Path != "/v1/me/player/play" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		got.Device = r.URL.Query().Get("device_id")
		var request struct{ URIs []string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		got.URIs = request.URIs
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := NewWebAPIClientWithBaseURL(staticToken, srv.URL+"/v1")
	c.SetSpacing(0, 0)
	want := []string{"spotify:track:b", "spotify:track:a"}
	if err := c.StartPlaybackURIs(context.Background(), "box device", want); err != nil {
		t.Fatal(err)
	}
	if got.Device != "box device" || !reflect.DeepEqual(got.URIs, want) {
		t.Fatalf("got %+v, want order %v", got, want)
	}
}
