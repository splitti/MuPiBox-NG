package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMediaCatalogAudiobookshelfStaysInApprovedLibraries(t *testing.T) {
	api, _, _ := absTestAPI(t, false)
	enableLibrarySearchTest(t, api.Store)
	if err := api.Store.SaveMediaSearchCatalogs("", []string{"audiobookshelf"}); err != nil {
		t.Fatal(err)
	}
	h := api.Handler()
	w := ttsRequest(t, h, http.MethodGet, catalogPath+"audiobookshelf&q=buch", "")
	items, code := catalogBody(t, w)
	if w.Code != http.StatusOK || len(items) != 1 || items[0].ID != "b1" || items[0].PlaybackTarget == nil {
		t.Fatalf("%d %q %s", w.Code, code, w.Body.String())
	}
	// A catalogue hit can be kept as a favourite, for a station too.
	for _, item := range []string{
		`{"item":{"id":"b1","title":"T","provider":"audiobookshelf","playback_target":{"provider":"audiobookshelf","type":"audiobookshelf-book","id":"b1"}}}`,
		`{"item":{"id":"u","title":"S","provider":"radio","playback_target":{"provider":"radio","type":"radio-browser-station","id":"u"}}}`,
	} {
		if w := ttsRequest(t, h, http.MethodPost, "/api/favorites/toggle", item); w.Code != http.StatusOK {
			t.Fatalf("favorite: %d %s", w.Code, w.Body.String())
		}
	}
	saved := ttsRequest(t, h, http.MethodGet, "/api/favorites", "").Body.String()
	for _, want := range []string{audiobookshelfTargetType, radioCatalogType} {
		if !strings.Contains(saved, want) {
			t.Errorf("favorite lost its %s target: %s", want, saved)
		}
	}
	target, _ := json.Marshal(items[0].PlaybackTarget)
	if w := ttsRequest(t, h, http.MethodPost, "/api/content/play", string(target)); w.Code != http.StatusOK {
		t.Fatalf("play: %d %s", w.Code, w.Body.String())
	}
	if w := ttsRequest(t, h, http.MethodPost, "/api/content/play", `{"provider":"audiobookshelf","type":"audiobookshelf-book","id":"other"}`); w.Code == http.StatusOK {
		t.Error("a book of an unapproved library was played")
	}
	if w := ttsRequest(t, h, http.MethodGet, "/api/audiobookshelf/cover/other", ""); w.Code != http.StatusNotFound {
		t.Errorf("cover of an unapproved library: %d", w.Code)
	}
}
