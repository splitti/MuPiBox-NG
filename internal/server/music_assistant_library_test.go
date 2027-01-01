package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

// libraryMA imitates the library lists of a Music Assistant server.
type libraryMA struct {
	mu     sync.Mutex
	rows   map[string][]map[string]any // by kind
	calls  []map[string]any
	failAt int // offset that answers with an error, -1 for none
	bare   bool
	hold   chan struct{}
}

func (m *libraryMA) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string
		Args    map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	m.mu.Lock()
	hold := m.hold
	m.mu.Unlock()
	if hold != nil {
		<-hold
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.Command == "music/albums/album_tracks" {
		id := fmt.Sprint(req.Args["item_id"])
		_ = json.NewEncoder(w).Encode([]map[string]any{{"item_id": "t" + id, "provider": "library", "name": "Title", "uri": "library://track/" + id, "media_type": "track"}})
		return
	}
	parts := strings.Split(req.Command, "/")
	if len(parts) != 3 || parts[0] != "music" {
		http.Error(w, "unknown", http.StatusBadRequest)
		return
	}
	rows, known := m.rows[parts[1]]
	if !known {
		http.Error(w, "unknown", http.StatusBadRequest)
		return
	}
	req.Args["command"] = req.Command
	m.calls = append(m.calls, req.Args)
	if req.Args["favorite"] == true || req.Args["favorite_only"] == true {
		rows = slices.DeleteFunc(slices.Clone(rows), func(row map[string]any) bool { return row["favorite"] != true })
	}
	var result any
	if parts[2] == "count" {
		result = len(rows)
	} else {
		offset, limit := int(req.Args["offset"].(float64)), int(req.Args["limit"].(float64))
		if m.failAt >= 0 && offset == m.failAt {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		result = rows[min(offset, len(rows)):min(offset+limit, len(rows))]
	}
	if !m.bare {
		result = map[string]any{"message_id": "1", "result": result}
	}
	_ = json.NewEncoder(w).Encode(result)
}

func (m *libraryMA) set(change func()) { m.mu.Lock(); change(); m.mu.Unlock() }

func maAlbums(names ...string) []map[string]any {
	rows := []map[string]any{}
	for i, name := range names {
		rows = append(rows, map[string]any{"item_id": fmt.Sprint(i), "provider": "library", "name": name,
			"uri": fmt.Sprintf("library://album/%d", i), "media_type": "album", "artists": []any{map[string]any{"name": "Band"}},
			"metadata": map[string]any{"images": []any{map[string]any{"proxy_id": fmt.Sprintf("img%d", i)}}}})
	}
	return rows
}

func newLibraryAPI(t *testing.T, rows map[string][]map[string]any) (*API, *store.Store, *libraryMA) {
	t.Helper()
	ma := &libraryMA{rows: rows, failAt: -1}
	server := httptest.NewServer(http.HandlerFunc(ma.serve))
	t.Cleanup(server.Close)
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", server.URL, "ma-token")
	t.Cleanup(api.backgroundWG.Wait)
	return api, db, ma
}

func browseMALibrary(t *testing.T, api *API, id, sortMode string) ProviderContentResponse {
	t.Helper()
	resp, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "music-assistant", Type: "library", ID: id, SortMode: sortMode})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func maLibraryNames(items []ProviderContentItem) []string {
	names := []string{}
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}

func TestMALibraryShortList(t *testing.T) {
	rows := maAlbums("Folge 10", "Folge 2", "Ärger", "Zoo")
	rows[3]["favorite"] = true
	rows = append(rows, rows[0], map[string]any{"item_id": "9", "name": "No address"})
	api, _, ma := newLibraryAPI(t, map[string][]map[string]any{"albums": rows})
	resp := browseMALibrary(t, api, "albums:all", "")
	if got := maLibraryNames(resp.Items); !slices.Equal(got, []string{"Folge 2", "Folge 10", "Zoo", "Ärger"}) {
		t.Fatalf("got %v", got)
	}
	first := resp.Items[0]
	if first.BrowseTarget == nil || first.BrowseTarget.Type != "album" || first.BrowseTarget.URI != "library://album/1" || first.Subtitle != "Band" ||
		first.Cover != "/api/external/music-assistant/image/img1" {
		t.Fatalf("unexpected album %+v %+v", first, first.BrowseTarget)
	}
	if _, sent := ma.calls[0]["favorite"]; sent || ma.calls[0]["order_by"] != "sort_name" {
		t.Fatalf("unexpected request %v", ma.calls[0])
	}
	if got := maLibraryNames(browseMALibrary(t, api, "albums:all", "natural_desc").Items); got[0] != "Ärger" {
		t.Fatalf("sorting ignored: %v", got)
	}
	if len(ma.calls) != 1 {
		t.Fatalf("the list was loaded %d times", len(ma.calls))
	}
	if got := maLibraryNames(browseMALibrary(t, api, "albums:favorites", "").Items); !slices.Equal(got, []string{"Zoo"}) {
		t.Fatalf("favourites %v", got)
	}
}

func TestMALibraryLongListIsGrouped(t *testing.T) {
	for _, count := range []int{maLibraryPage, 2*maLibraryPage + 7} {
		names := []string{"99 Luftballons", "Äpfel", "…"}
		for i := len(names); i < count; i++ {
			names = append(names, fmt.Sprintf("%c Album %d", 'A'+rune(i%3), i))
		}
		api, _, ma := newLibraryAPI(t, map[string][]map[string]any{"albums": maAlbums(names...)})
		ma.bare = true
		resp := browseMALibrary(t, api, "albums:all", "")
		if got := maLibraryNames(resp.Items); !slices.Equal(got, []string{"0-9", "A", "B", "C", "#"}) {
			t.Fatalf("groups %v", got)
		}
		if got := maLibraryNames(browseMALibrary(t, api, "albums:all", "alpha_desc").Items); !slices.Equal(got, []string{"C", "B", "A", "0-9", "#"}) {
			t.Fatalf("groups backwards %v", got)
		}
		total := 0
		for _, group := range resp.Items {
			if group.BrowseTarget == nil || group.PlaybackTarget != nil || group.Cover == "" {
				t.Fatalf("group %+v", group)
			}
			inside := browseMALibrary(t, api, group.BrowseTarget.ID, "")
			total += len(inside.Items)
			if group.Name == "A" && !slices.Contains(maLibraryNames(inside.Items), "Äpfel") {
				t.Fatal("Ä is not filed under A")
			}
		}
		if total != count {
			t.Fatalf("%d of %d titles", total, count)
		}
	}
}

func TestMALibraryFailures(t *testing.T) {
	names := make([]string, maLibraryPage+1)
	for i := range names {
		names[i] = fmt.Sprintf("A %d", i)
	}
	api, db, ma := newLibraryAPI(t, map[string][]map[string]any{"albums": maAlbums(names...), "playlists": {}})
	ma.failAt = maLibraryPage
	target := ContentBrowseTarget{Provider: "music-assistant", Type: "library", ID: "albums:all"}
	if resp, err := api.browseProviderContent(context.Background(), target); err == nil {
		t.Fatalf("half a library was shown: %d", len(resp.Items))
	}
	ma.set(func() { ma.failAt = -1 })
	browseMALibrary(t, api, "albums:all", "")

	// An old list stays visible while the server is gone.
	api.maLibrary.mu.Lock()
	api.maLibrary.lists["albums:all"].at = time.Now().Add(-time.Hour)
	api.maLibrary.mu.Unlock()
	ma.set(func() { ma.failAt = 0 })
	if got := browseMALibrary(t, api, "albums:all:A", ""); len(got.Items) != len(names) {
		t.Fatalf("%d titles", len(got.Items))
	}
	api.backgroundWG.Wait()
	if got := browseMALibrary(t, api, "albums:all:A", ""); len(got.Items) != len(names) {
		t.Fatalf("%d titles after a failed renewal", len(got.Items))
	}
	api.backgroundWG.Wait()

	// Another account never sees the list of the first one.
	if err := db.SaveExternalProviderToken("music-assistant", "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.browseProviderContent(context.Background(), target); err == nil {
		t.Fatal("list of another account")
	}
	ma.set(func() { ma.failAt = -1 })
	if got := browseMALibrary(t, api, "playlists:all", ""); len(got.Items) != 0 || !got.Complete {
		t.Fatalf("empty library %+v", got)
	}
	for _, id := range []string{"", "albums", "tracks:all", "albums:none", "albums:all:"} {
		target.ID = id
		if _, err := api.browseProviderContent(context.Background(), target); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestMALibraryLoadSurvivesImpatience(t *testing.T) {
	api, _, ma := newLibraryAPI(t, map[string][]map[string]any{"albums": maAlbums("One")})
	hold := make(chan struct{})
	ma.set(func() { ma.hold = hold })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 3 {
		if _, err := api.maLibraryChildren(ctx, "albums:all", ""); err == nil {
			t.Fatal("no answer yet")
		}
	}
	ma.set(func() { ma.hold = nil })
	close(hold)
	if got := browseMALibrary(t, api, "albums:all", ""); len(got.Items) != 1 || len(ma.calls) != 1 {
		t.Fatalf("%d titles, %d requests", len(got.Items), len(ma.calls))
	}
}

func TestMALibraryArtistsAndAudiobooks(t *testing.T) {
	api, _, ma := newLibraryAPI(t, map[string][]map[string]any{
		"artists": {{"item_id": "1", "provider": "library", "name": "Band", "uri": "library://artist/1", "media_type": "artist"}},
		"audiobooks": {
			{"item_id": "2", "provider": "library", "name": "Buch", "uri": "library://audiobook/2", "authors": []any{"Anna", map[string]any{"name": "Ben"}}},
			{"item_id": "3", "provider": "library", "name": "Heft", "uri": "library://audiobook/3", "authors": "odd"},
		},
	})
	artist := browseMALibrary(t, api, "artists:all", "").Items[0]
	if artist.BrowseTarget == nil || artist.BrowseTarget.Type != "artist" || ma.calls[0]["album_artists_only"] != true {
		t.Fatalf("artist %+v %v", artist, ma.calls)
	}
	books := browseMALibrary(t, api, "audiobooks:all", "").Items
	if len(books) != 2 || books[0].Subtitle != "Anna, Ben" || books[1].Subtitle != "" || books[0].PlaybackTarget == nil ||
		books[0].PlaybackTarget.Type != "audiobook" || books[0].PlaybackTarget.URI != "library://audiobook/2" {
		t.Fatalf("books %+v", books)
	}
}

func TestMALibraryTile(t *testing.T) {
	api, db, _ := newLibraryAPI(t, map[string][]map[string]any{"albums": maAlbums("One"), "artists": {}})
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{{ID: "ma-row", Labels: map[string]string{"de": "MA"}, Provider: "music-assistant", SortMode: "alpha_desc"}}}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/external/music-assistant/content"
	for _, id := range []string{"tracks:all", "albums:all:A"} {
		if w := ttsRequest(t, api.Handler(), http.MethodPost, path, `{"row_id":"ma-row","media_type":"library","provider_id":"`+id+`","provider_uri":"x","name":"Alle"}`); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", id, w.Code)
		}
	}
	w := ttsRequest(t, api.Handler(), http.MethodPost, path, `{"row_id":"ma-row","media_type":"library","provider_id":"albums:all","provider_uri":"http://elsewhere/","source":"x","name":"Alle Alben"}`)
	var saved store.ExternalContentItem
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || saved.ProviderURI != "library://albums/all" || saved.Source != "library" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	tile := api.Home().Categories[0].Rows[0].Items[0]
	if tile.BrowseTarget == nil || tile.BrowseTarget.Type != "library" || tile.BrowseTarget.SortMode != "alpha_desc" || tile.PlaybackTarget != nil || tile.TileQuotaID != "" {
		t.Fatalf("tile %+v %+v", tile, tile.BrowseTarget)
	}
	if len(browseMALibrary(t, api, tile.BrowseTarget.ID, "").Items) != 1 {
		t.Fatal("tile is empty")
	}
	api.backgroundWG.Wait()
	if tile = api.Home().Categories[0].Rows[0].Items[0]; tile.Cover != "/api/external/music-assistant/image/img0" {
		t.Fatalf("cover %q", tile.Cover)
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/music-assistant/library", "")
	var counts struct{ Counts map[string]int }
	if err := json.Unmarshal(w.Body.Bytes(), &counts); err != nil || len(counts.Counts) != 4 || counts.Counts["albums:all"] != 1 || counts.Counts["albums:favorites"] != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Random playback looks into the library, through the letters down to an album
// or title, and not only at the start of the alphabet.
func TestMALibraryRandomPlayback(t *testing.T) {
	names := []string{}
	for i := range 600 {
		names = append(names, fmt.Sprintf("%c Album %d", 'A'+rune(i%26), i))
	}
	api, db, _ := newLibraryAPI(t, map[string][]map[string]any{"albums": maAlbums(names...)})
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.RandomPlayback.Enabled = true
	settings.Services.RandomPlayback.Providers = []string{"music-assistant"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{{ID: "ma-row", Labels: map[string]string{"de": "MA"}, Provider: "music-assistant"}}}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/external/music-assistant/content", `{"row_id":"ma-row","media_type":"library","provider_id":"albums:all","name":"Alle"}`); w.Code >= 300 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	found := map[string]bool{}
	for range 12 {
		target, err := api.resolveRandomPlaybackTarget(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if target.Provider != "music-assistant" || !strings.HasPrefix(target.URI, "library://") {
			t.Fatalf("target %+v", target)
		}
		found[target.URI] = true
	}
	if len(found) < 4 {
		t.Fatalf("always the same: %v", found)
	}
}
