package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	applepodcastsprovider "mupibox/internal/providers/applepodcasts"
	ardsoundsprovider "mupibox/internal/providers/ardsounds"
)

func TestMediaCatalogShowsOpenLikeConfiguredOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apple" {
			_, _ = w.Write([]byte(`{"results":[{"collectionId":7,"collectionName":"Maus","artistName":"WDR","feedUrl":"https://example.org/maus.xml"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"programSets":{"nodes":[{"coreId":"urn:ard:show:1234567890abcdef","title":"Maus","publicationService":{"organizationName":"WDR"}}]}}}`))
	}))
	defer srv.Close()
	api, db := radioTestAPI(t)
	api.ApplePodcasts = applepodcastsprovider.NewClientWithHTTP(srv.Client(), time.Minute)
	api.ApplePodcasts.Endpoint = srv.URL + "/apple"
	api.ARDSounds = ardsoundsprovider.NewClientWithHTTP(srv.Client())
	api.ARDSounds.Endpoint = srv.URL + "/ard"
	enableLibrarySearchTest(t, db)
	if err := db.SaveMediaSearchCatalogs("", []string{"podcast", "ard-sounds"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"podcast": "feed", "ard-sounds": "show"} {
		w := ttsRequest(t, api.Handler(), http.MethodGet, catalogPath+id+"&q=maus", "")
		items, code := catalogBody(t, w)
		if w.Code != http.StatusOK || len(items) != 1 {
			t.Fatalf("%s: %d %q %s", id, w.Code, code, w.Body.String())
		}
		item := items[0]
		if item.BrowseTarget == nil || item.BrowseTarget.Type != want || item.BrowseTarget.ID == "" || item.Creator != "WDR" || item.GroupKey != "show|maus|wdr" {
			t.Errorf("%s: %+v target %+v", id, item, item.BrowseTarget)
		}
	}
}
