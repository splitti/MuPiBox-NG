package server

import (
	"encoding/json"
	"image/color"
	"net/http"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func homeOverHTTP(t *testing.T, h http.Handler) Home {
	t.Helper()
	w := ttsRequest(t, h, http.MethodGet, "/api/home", "")
	if w.Code != http.StatusOK {
		t.Fatalf("home: %d %s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestCategoryPictureReachesHomeAndLeavesWithTheCategory(t *testing.T) {
	api, _, _ := phase21ArtworkAPI(t)
	h := api.Handler()
	if home := homeOverHTTP(t, h); home.Categories[0].Cover != "" || home.GroupCovers != nil {
		t.Fatalf("a category without an own picture must not have one: %+v", home)
	}
	// Without an own picture the admin shows what the card will show.
	w := ttsRequest(t, h, http.MethodGet, "/api/admin/media-artwork?kind=category&id=music", "")
	var status userMediaArtworkStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.HasCustom || !strings.HasPrefix(status.EffectiveCover, "/api/cover/") {
		t.Fatalf("automatic cover: %v %+v", err, status)
	}

	// The cached Home answer has to notice the new pictures at once.
	status = phase21UploadCover(t, h, "category", "music", color.RGBA{R: 200, A: 255})
	group := phase21UploadCover(t, h, "category", "community-games", color.RGBA{G: 200, A: 255})
	home := homeOverHTTP(t, h)
	if home.Categories[0].Cover == "" || home.Categories[0].Cover != status.CustomCover {
		t.Fatalf("category cover %q, want %q", home.Categories[0].Cover, status.CustomCover)
	}
	if len(home.GroupCovers) != 1 || home.GroupCovers["community-games"] != group.CustomCover {
		t.Fatalf("group covers: %v", home.GroupCovers)
	}
	// The picture of a category is not the cover of a collection of that name.
	if api.userMediaArtworkURL("collection", "music") != "" {
		t.Fatal("category picture shown as collection cover")
	}

	nav, err := api.Store.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	save := func(nav store.Navigation) {
		t.Helper()
		raw, err := json.Marshal(nav)
		if err != nil {
			t.Fatal(err)
		}
		if w := ttsRequest(t, h, http.MethodPut, "/api/admin/navigation", string(raw)); w.Code != http.StatusOK {
			t.Fatalf("navigation: %d %s", w.Code, w.Body.String())
		}
	}
	nav.Categories = append(nav.Categories, store.Category{ID: "stories", Labels: map[string]string{"en": "Stories"}})
	save(nav)
	if api.userMediaArtworkURL("category", "music") == "" {
		t.Fatal("picture lost although the category stayed")
	}
	nav.Categories = nav.Categories[1:]
	save(nav)
	if api.userMediaArtworkURL("category", "music") != "" {
		t.Fatal("the picture of a deleted category stayed on the box")
	}
	if api.userMediaArtworkURL("category", "community-games") == "" {
		t.Fatal("the picture of an app group was deleted with another category")
	}
}

func TestCategoryPictureNeedsAUsableID(t *testing.T) {
	api, _, _ := phase21ArtworkAPI(t)
	for _, id := range []string{"", strings.Repeat("a", 161)} {
		if _, err := api.validateUserMediaArtworkTarget("category", id); err == nil {
			t.Fatalf("accepted id of length %d", len(id))
		}
	}
}
