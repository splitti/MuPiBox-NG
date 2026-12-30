package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// An Immich 2.x: the plain list has only the own album, the search only the
// own picture of the shared one; the album itself names all pictures.
func TestImmichAlbumsSharedWithTheBox(t *testing.T) {
	const own, ours = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	var newer, whole atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/api/albums" && r.URL.Query().Get("shared") == "true":
			_, _ = io.WriteString(w, `[{"id":"`+ours+`","albumName":"Oma und Opa","assetCount":4,"shared":true,"updatedAt":"1"}]`)
		case r.URL.Path == "/api/albums":
			_, _ = io.WriteString(w, `[{"id":"`+own+`","albumName":"Urlaub","assetCount":1,"shared":false,"updatedAt":"1"}]`)
		case r.URL.Path == "/api/albums/"+ours:
			whole.Add(1)
			if newer.Load() == 1 {
				_, _ = io.WriteString(w, `{"id":"`+ours+`","albumUsers":[{"assets":[1]}],"assetCount":4}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"`+ours+`","albumUsers":[{"assets":[1]}],"assets":[
				{"id":"a1","type":"IMAGE","originalFileName":"eins.jpg","exifInfo":{"make":"x"}},
				{"id":"a2","type":"IMAGE","isTrashed":true},{"id":"a3","type":"VIDEO","originalFileName":"film.mp4"},
				{"id":"a4","type":"IMAGE","visibility":"locked"},{"id":"a5","type":"IMAGE","originalFileName":"zwei.jpg"}],"order":"desc"}`)
		case r.URL.Path == "/api/search/statistics":
			_, _ = io.WriteString(w, `{"total":1}`)
		case r.URL.Path == "/api/search/metadata":
			name := "own"
			if strings.Contains(string(body), ours) {
				name = "found"
			}
			_, _ = io.WriteString(w, `{"assets":{"items":[{"id":"`+name+`","type":"IMAGE"}],"nextPage":null}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	box := func() *API {
		a, db := externalMediaTestAPI(t)
		settings, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		gallery := &settings.Services.Gallery
		gallery.Enabled, gallery.ImmichEnabled, gallery.ImmichURL, gallery.ImmichAlbums = true, true, server.URL, []string{own, ours}
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveGalleryImmichKey("key"); err != nil {
			t.Fatal(err)
		}
		return a
	}
	photos := func(a *API, page, size int, videos bool) (names []string, more bool) {
		t.Helper()
		result, err := a.galleryImmichPage(context.Background(), ours, page, size, videos)
		if err != nil {
			t.Fatal(err)
		}
		for _, photo := range result["photos"].([]galleryPhoto) {
			names = append(names, photo.Title)
		}
		return names, result["has_more"].(bool)
	}

	a := box()
	albums, err := a.galleryImmichAlbums(context.Background(), false)
	if err != nil || len(albums) != 2 || albums[0].Name != "Urlaub" || albums[1].Name != "Oma und Opa" || albums[1].Count != 2 {
		t.Fatalf("albums %+v, %v", albums, err)
	}
	if names, more := photos(a, 1, 1, false); len(names) != 1 || names[0] != "eins.jpg" || !more {
		t.Fatalf("first page %v %v", names, more)
	}
	if names, more := photos(a, 2, 1, false); len(names) != 1 || names[0] != "zwei.jpg" || more {
		t.Fatalf("second page %v %v", names, more)
	}
	if names, _ := photos(a, 1, 10, true); len(names) != 3 {
		t.Fatalf("with videos %v", names)
	}
	if whole.Load() != 1 {
		t.Fatalf("the album was read %d times", whole.Load())
	}
	// The screensaver may ask for a page before anybody opened the list.
	if names, _ := photos(box(), 1, 10, false); len(names) != 2 {
		t.Fatalf("page without the list %v", names)
	}
	// Newer versions leave the pictures to the search.
	newer.Store(1)
	if names, _ := photos(box(), 1, 10, false); len(names) != 1 {
		t.Fatalf("newer version %v", names)
	}
}
