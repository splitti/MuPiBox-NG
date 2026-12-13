package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"mupibox/internal/store"
)

func TestMusicAssistantAlbumSortModes(t *testing.T) {
	names := []string{"Folge 8", "Folge 3", "Folge 50", "002/Der Kürbis-Wettbewerb", "004/Ein Picknick", "Folge 10", "Folge 1", "Zebra", "Apfel"}
	numeric := []string{"Folge 1", "002/Der Kürbis-Wettbewerb", "Folge 3", "004/Ein Picknick", "Folge 8", "Folge 10", "Folge 50", "Apfel", "Zebra"}
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"", numeric}, {"manual", numeric}, {"numeric_asc", numeric},
		{"numeric_desc", []string{"Folge 50", "Folge 10", "Folge 8", "004/Ein Picknick", "Folge 3", "002/Der Kürbis-Wettbewerb", "Folge 1", "Zebra", "Apfel"}},
		{"natural_asc", []string{"002/Der Kürbis-Wettbewerb", "004/Ein Picknick", "Apfel", "Folge 1", "Folge 3", "Folge 8", "Folge 10", "Folge 50", "Zebra"}},
		{"alpha_asc", []string{"002/Der Kürbis-Wettbewerb", "004/Ein Picknick", "Apfel", "Folge 1", "Folge 10", "Folge 3", "Folge 50", "Folge 8", "Zebra"}},
		{"date_asc", names},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			items := make([]spotifyChild, len(names))
			for i, n := range names {
				items[i].Name = n
			}
			sortMusicAssistantAlbums(items, tc.mode)
			got := make([]string, len(items))
			for i, item := range items {
				got[i] = item.Name
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestMusicAssistantBrowseHonorsRowSortAndPreservesTracks(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Command string
			Args    map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "bad request", 400)
			return
		}
		kind := "album"
		if req.Command == "music/albums/album_tracks" || req.Command == "music/playlists/playlist_tracks" {
			kind = "track"
		} else if req.Command != "music/artists/artist_albums" {
			t.Errorf("unexpected command %s", req.Command)
			http.Error(w, "bad command", 400)
			return
		}
		if req.Args["provider_instance_id_or_domain"] != "library" {
			t.Errorf("provider source changed: %v", req.Args)
		}
		rows := []map[string]any{}
		for _, n := range []string{"10", "2", "1"} {
			rows = append(rows, map[string]any{"item_id": n, "provider": "library", "name": "Folge " + n, "uri": "library://" + kind + "/" + n, "media_type": kind})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"message_id": "1", "partial": false, "result": rows})
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{{ID: "ma-row", Labels: map[string]string{"de": "MA"}, Provider: "music-assistant", Collection: true, SortMode: "numeric_desc"}}}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertExternalContentItem(store.ExternalContentItem{RowID: "ma-row", Provider: "music-assistant", MediaType: "artist", ProviderID: "artist1", ProviderURI: "library://artist/artist1", Source: "library", Name: "Peppa Pig"}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	target := home.Categories[0].Rows[0].Items[0].BrowseTarget
	if target == nil || target.SortMode != "numeric_desc" || target.Source != "library" || target.Type != "artist" {
		t.Fatalf("unexpected browse target %+v", target)
	}
	resp, err := api.browseProviderContent(context.Background(), *target)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 3 || resp.Items[0].Name != "Folge 10" || resp.Items[1].Name != "Folge 2" || resp.Items[2].Name != "Folge 1" {
		t.Fatalf("unexpected albums %+v", resp.Items)
	}
	for _, kind := range []string{"album", "playlist"} {
		children, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "music-assistant", Type: kind, ID: "1", URI: "library://" + kind + "/1", Source: "library", SortMode: "numeric_asc"})
		if err != nil {
			t.Fatal(err)
		}
		if len(children.Items) != 3 || children.Items[0].Name != "Folge 10" || children.Items[1].Name != "Folge 2" || children.Items[2].Name != "Folge 1" {
			t.Fatalf("%s track order changed: %+v", kind, children.Items)
		}
	}
}
