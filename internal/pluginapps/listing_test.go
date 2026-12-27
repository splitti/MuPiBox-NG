package pluginapps

import (
	"context"
	"net/http"
	"slices"
	"testing"
)

func TestListingCategoriesComeOnlyFromTheMetadataFile(t *testing.T) {
	service := NewCatalogService()
	service.Client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != CatalogDatesURL {
			return fakeResponse(404, nil), nil
		}
		return fakeResponse(200, []byte(`{"schema":1,"apps":{
			"a.one":{"storeCategories":["audiobooks","learning"]},
			"a.two":{"storeCategories":["games","games"]},
			"a.three":{"storeCategories":["games","music","tools","other"]},
			"a.four":{"storeCategories":["weather"],"storeCategory":"streaming"}}}`)), nil
	})
	catalog := Catalog{Apps: []CatalogEntry{{ID: "a.one", StoreCategory: "music"}, {ID: "a.two"}, {ID: "a.three"}, {ID: "a.four"},
		{ID: "a.five", StoreCategories: []string{"games"}}}}
	service.applyListingMetadata(context.Background(), &catalog)
	if got := catalog.Apps[0]; !slices.Equal(got.StoreCategories, []string{"audiobooks", "learning"}) || got.StoreCategory != "music" {
		t.Fatalf("%+v", got)
	}
	for _, entry := range catalog.Apps[1:] {
		if entry.StoreCategories != nil || entry.StoreCategory != "" {
			t.Fatalf("accepted: %+v", entry)
		}
	}
	if ValidStoreCategory("audiobooks") {
		t.Fatal("manifests and apps.json must stay as older releases know them")
	}
}
