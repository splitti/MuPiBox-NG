package server

import (
	"encoding/json"
	"mupibox/internal/library"
	"mupibox/internal/store"
	"net/http"
	"strings"
	"testing"
)

// Enable the opt-in search feature through the same persisted box setting
// consumed by /api/info and the Admin UI.
func enableLibrarySearchTest(t *testing.T, db *store.Store) {
	t.Helper()
	settings, ok, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		settings = store.NormalizeBoxSettings(store.BoxSettings{
			Language: "de", AdminLanguage: "de",
			Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
			Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		})
	}
	settings.ContentDisplay.SearchEnabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func TestMediaSearchToggleGatesRoute(t *testing.T) {
	api, db := radioTestAPI(t)
	handler := api.Handler()
	search := func() int {
		return ttsRequest(t, handler, http.MethodGet, "/api/library/search?q=Benjamin", "").Code
	}
	if got := search(); got != http.StatusForbidden {
		t.Fatalf("search must be opt-in (got %d)", got)
	}
	enableLibrarySearchTest(t, db)
	if got := search(); got != http.StatusOK {
		t.Fatalf("enabled search returned %d", got)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ContentDisplay.SearchEnabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := search(); got != http.StatusForbidden {
		t.Fatalf("search remained accessible after disabling: %d", got)
	}
}

func TestMediaLibrarySearchAcrossConfiguredAndIndexedSources(t *testing.T) {
	api, db := radioTestAPI(t)
	enableLibrarySearchTest(t, db)
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "media", Labels: map[string]string{"de": "Medien"}, Rows: []store.Row{{ID: "radio-row", Provider: "radio"}}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr", DisplayName: "WDR 2", StreamURL: "http://radio.invalid/test"}); err != nil {
		t.Fatal(err)
	}
	api.Library = &library.Library{Folders: []library.Folder{
		{ID: "local1", Name: "Benjamin Blümchen", Relative: "Hörspiele/Benjamin", Tracks: []library.Track{{Title: "Der Zoo"}}},
		{ID: "nas1", Name: "Ninjago Folge 1", Source: "nas:example:", Relative: "Serien/Ninjago", Tracks: []library.Track{{Title: "Der Drache"}}},
		{ID: "nas2", Name: "Folge 2", Source: "nas:example:", Relative: "Serien", Tracks: []library.Track{{Title: "Das Geheimnis von Ninjago"}}},
	}}
	cases := []struct{ query, source, wantProvider string }{
		{"WDR", "all", "radio"},
		{"Blumchen", "all", "local-library"},
		{"Ninjago", "nas-library", "nas-library"},
		{"Drache", "all", "nas-library"},
		{"Geheimnis", "all", "nas-library"},
	}
	for _, tc := range cases {
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/search?q="+tc.query+"&source="+tc.source, "")
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", tc.query, w.Code, w.Body.String())
		}
		var data struct {
			Items   []ProviderContentItem `json:"items"`
			Total   int                   `json:"total"`
			Limited bool                  `json:"limited"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range data.Items {
			if item.Provider == tc.wantProvider {
				if item.PlaybackTarget == nil && item.BrowseTarget == nil {
					t.Errorf("not playable/browsable: %+v", item)
				}
				found = true
			}
		}
		if !found {
			t.Errorf("%s/%s no %s: %+v", tc.query, tc.source, tc.wantProvider, data)
		}
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/search?q=WDR&source=nas-library", "")
	if w.Code != 200 || w.Body.String() == "" {
		t.Fatalf("filtered request: %d %s", w.Code, w.Body.String())
	}
	var filtered struct {
		Items []ProviderContentItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Items) != 0 {
		t.Fatalf("unexpected cross-provider results: %+v", filtered.Items)
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/nas/sources", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "nas:example:") {
		t.Fatalf("NAS source list unavailable: %d %s", w.Code, w.Body.String())
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/search?q=x", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("short query: %d", w.Code)
	}
}

func TestMediaSearchNormalizationAndMediaWhitelist(t *testing.T) {
	if mediaMatchScore("Benjamin Blümchen", "", "", "blumchen") != 70 {
		t.Fatal("umlaut-insensitive prefix search missing")
	}
	if libraryAudioProvider("games") || !libraryAudioProvider("nas-library") {
		t.Fatal("non-media providers entered the catalog")
	}
}
