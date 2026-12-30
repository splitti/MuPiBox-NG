package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	immichOma = "11111111-1111-4111-8111-111111111111"
	immichMia = "22222222-2222-4222-8222-222222222222"
	immichWeg = "33333333-3333-4333-8333-333333333333"
)

// mockImmichPeople answers like Immich; denied names the permissions the API
// key lacks.
func mockImmichPeople(t *testing.T, selected []string, denied ...string) *API {
	t.Helper()
	refuse := func(right string) bool {
		for _, d := range denied {
			if d == right {
				return true
			}
		}
		return false
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		pictures := func(body map[string]any) []immichAsset {
			all := []immichAsset{}
			if body["isFavorite"] == true {
				all = []immichAsset{{ID: "herz", Type: "IMAGE"}, {ID: "herzfilm", Type: "VIDEO"}}
			}
			if people, ok := body["personIds"].([]any); ok {
				all = []immichAsset{{ID: "oma-neu", Type: "IMAGE"}, {ID: "oma-alt", Type: "IMAGE"}}
				if len(people) == 2 {
					all = all[:1]
				}
			}
			out := []immichAsset{}
			for _, asset := range all {
				if body["type"] == nil || body["type"] == asset.Type {
					out = append(out, asset)
				}
			}
			return out
		}
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["albumIds"] != nil {
				t.Errorf("a collection was searched as an album: %v", body)
			}
		}
		switch {
		case r.URL.Path == "/api/albums":
			reply([]immichAlbum{})
		case r.URL.Path == "/api/search/statistics":
			reply(map[string]int{"total": len(pictures(body))})
		case r.URL.Path == "/api/search/metadata":
			found := pictures(body)
			if size := int(body["size"].(float64)); len(found) > size {
				found = found[:size]
			}
			reply(map[string]any{"assets": map[string]any{"items": found, "nextPage": nil}})
		case strings.HasPrefix(r.URL.Path, "/api/people") && refuse("person.read"),
			strings.HasPrefix(r.URL.Path, "/api/memories") && refuse("memory.read"):
			http.Error(w, "missing permission", http.StatusForbidden)
		case r.URL.Path == "/api/people":
			reply(map[string]any{"people": []immichPerson{{ID: immichOma, Name: "Oma"}, {ID: immichMia, Name: "Mia"},
				{ID: immichWeg, Name: " "}}, "hasNextPage": false})
		case r.URL.Path == "/api/people/"+immichOma:
			reply(immichPerson{ID: immichOma, Name: "Oma"})
		case r.URL.Path == "/api/people/"+immichMia:
			reply(immichPerson{ID: immichMia, Name: "Mia"})
		case r.URL.Path == "/api/people/"+immichOma+"/thumbnail":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("gesicht"))
		case r.URL.Path == "/api/memories":
			if r.URL.Query().Get("for") != time.Now().Format("2006-01-02") {
				t.Errorf("memories asked for %q", r.URL.RawQuery)
			}
			reply([]immichMemory{
				{MemoryAt: "2023-01-01T00:00:00.000Z", Assets: []immichAsset{{ID: "alt", Type: "IMAGE"}, {ID: "neu", Type: "IMAGE"},
					{ID: "versteckt", Type: "IMAGE", Visibility: "hidden"}}},
				{MemoryAt: "2025-01-01T00:00:00.000Z", Assets: []immichAsset{{ID: "neu", Type: "IMAGE"},
					{ID: "muell", Type: "IMAGE", IsTrashed: true}, {ID: "film", Type: "VIDEO"}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	api, db := enabledGalleryAPI(t)
	t.Cleanup(func() { db.Close(); remote.Close() })
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Services.Gallery.ImmichEnabled = true
	settings.Services.Gallery.ImmichURL = remote.URL
	settings.Services.Gallery.ImmichAlbums = selected
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveGalleryImmichKey("gallery-secret"); err != nil {
		t.Fatal(err)
	}
	api.GalleryDir = t.TempDir()
	return api
}

func immichTitles(page map[string]any) []string {
	ids := []string{}
	for _, photo := range page["photos"].([]galleryPhoto) {
		ids = append(ids, strings.Split(strings.TrimPrefix(photo.URL, "/api/gallery/immich/image/"), "/")[1])
	}
	for i := range ids {
		ids[i], _, _ = strings.Cut(ids[i], "?")
	}
	return ids
}

func TestImmichFavoritesPeopleAndMemories(t *testing.T) {
	both := immichPeoplePrefix + immichOma + "_" + immichMia
	api := mockImmichPeople(t, []string{immichFavoritesID, immichPeoplePrefix + immichOma, both,
		immichPeoplePrefix + immichWeg, immichMemoriesID})
	albums, err := api.galleryImmichAlbums(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	type shown struct {
		name  string
		count int
	}
	got := []shown{}
	for _, album := range albums {
		got = append(got, shown{album.Name, album.Count})
	}
	want := []shown{{api.galleryText(immichFavoritesNames), 1}, {"Oma", 2}, {"Oma & Mia", 1}, {api.galleryText(immichMemoriesNames), 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("albums = %v, want %v", got, want)
	}
	page, err := api.galleryImmichPage(context.Background(), immichMemoriesID, 1, 1, false)
	if err != nil || !reflect.DeepEqual(immichTitles(page), []string{"neu"}) || page["has_more"] != true {
		t.Fatalf("first memory page = %v %v", page, err)
	}
	page, err = api.galleryImmichPage(context.Background(), immichMemoriesID, 2, 1, false)
	if err != nil || !reflect.DeepEqual(immichTitles(page), []string{"alt"}) || page["has_more"] != false {
		t.Fatalf("second memory page = %v %v", page, err)
	}
	if page, err = api.galleryImmichPage(context.Background(), immichMemoriesID, 9, 10, false); err != nil || len(immichTitles(page)) != 0 {
		t.Fatalf("page past the end = %v %v", page, err)
	}
	// The face of the person is served, but only with the signature of the box.
	fetch := func(address string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, address, nil))
		return w
	}
	if w := fetch(albums[1].Cover); w.Code != http.StatusOK || w.Body.String() != "gesicht" {
		t.Fatalf("face = %d %q", w.Code, w.Body.String())
	}
	if w := fetch(strings.Replace(albums[1].Cover, immichOma+"?", immichMia+"?", 1)); w.Code != http.StatusNotFound {
		t.Fatalf("another face with this signature = %d", w.Code)
	}
}

func TestImmichCollectionsNeedTheirChoiceAndPermissions(t *testing.T) {
	api := mockImmichPeople(t, []string{immichPeoplePrefix + immichOma, immichMemoriesID}, "person.read", "memory.read")
	albums, err := api.galleryImmichAlbums(context.Background(), false)
	if err != nil || len(albums) != 0 {
		t.Fatalf("without the permissions = %v %v", albums, err)
	}
	if _, err := api.galleryImmichPage(context.Background(), immichFavoritesID, 1, 10, false); err == nil {
		t.Fatal("favourites were not chosen, but shown")
	}
	w := httptest.NewRecorder()
	api.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin/gallery/immich/albums", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"people_allowed":false`) ||
		!strings.Contains(w.Body.String(), `"memories_allowed":false`) {
		t.Fatalf("settings page = %d %s", w.Code, w.Body.String())
	}
}

func TestImmichPeopleOf(t *testing.T) {
	for id, want := range map[string]int{
		immichPeoplePrefix + immichOma:                                     1,
		immichPeoplePrefix + immichOma + "_" + immichMia + "_" + immichWeg: 3,
		immichPeoplePrefix + immichOma + "_" + immichOma:                   0,
		immichPeoplePrefix + "../albums":                                   0,
		immichPeoplePrefix:                                                 0,
		immichOma:                                                          0,
		immichPeoplePrefix + strings.Repeat(immichOma+"_", 3) + immichMia:  0,
	} {
		if got := len(immichPeopleOf(id)); got != want {
			t.Errorf("%s: %d people, want %d", id, got, want)
		}
	}
}

func TestImmichMemoryOfDay(t *testing.T) {
	now := time.Date(2026, 3, 7, 18, 0, 0, 0, time.UTC)
	for at, want := range map[string]bool{"2020-03-07T00:00:00.000Z": true, "2026-03-07T00:00:00.000Z": false,
		"2020-03-08T00:00:00.000Z": false, "": false} {
		if immichMemoryOfDay(immichMemory{MemoryAt: at}, now) != want {
			t.Errorf("memory of %q", at)
		}
	}
	shown := immichMemory{ShowAt: "2026-03-07T00:00:00.000Z", HideAt: "2026-03-07T23:59:59.999Z"}
	if !immichMemoryOfDay(shown, now) || immichMemoryOfDay(shown, now.AddDate(0, 0, 1)) {
		t.Error("showAt/hideAt ignored")
	}
}
