package pluginapps

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The store works with every kind of index, and only the index names pictures.
func TestPreviewIndexNeverDamagesTheCatalog(t *testing.T) {
	const good = "0123456789abcdef"
	many := `["` + strings.Repeat(good+`","`, 11) + good + `"]`
	for name, c := range map[string]struct {
		status int
		body   string
		want   int
	}{
		"missing":      {404, "", 0},
		"no JSON":      {200, "<html>", 0},
		"later schema": {200, `{"schema":2,"apps":{"community.game":["` + good + `"]}}`, 0},
		"wrong type":   {200, `{"schema":1,"apps":{"community.game":{"a":1}}}`, 0},
		"no checksum":  {200, `{"schema":1,"apps":{"community.game":["../../x"]}}`, 0},
		"other app":    {200, `{"schema":1,"apps":{"community.x":["` + good + `"]}}`, 0},
		"two":          {200, `{"schema":1,"note":"x","apps":{"community.bad":5,"community.game":["` + good + `","` + good + `"]}}`, 2},
		"too many":     {200, `{"schema":1,"apps":{"community.game":` + many + `}}`, MaxPreviews},
	} {
		t.Run(name, func(t *testing.T) {
			feed, _ := json.Marshal(Catalog{Schema: 1, Apps: []CatalogEntry{{ID: "community.game", Name: "Game", Description: "A game", Author: "A", Category: "games",
				Version: "1.0.0", ReleaseTag: "v1.0.0", Asset: "game.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: []string{}, Previews: []string{"from-the-catalog"}}}})
			s := &CatalogService{Client: &http.Client{Transport: fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case CatalogURL:
					return fakeResponse(200, feed), nil
				case previewIndexURL:
					return fakeResponse(c.status, []byte(c.body)), nil
				}
				return fakeResponse(404, nil), nil
			})}}
			catalog, err := s.Cached(context.Background(), 0)
			if err != nil || len(catalog.Apps) != 1 || len(catalog.Apps[0].Previews) != c.want {
				t.Fatalf("%v %+v", err, catalog.Apps)
			}
		})
	}
}

// The own game comes from its own signed feed and is added to the store
// afterwards; it gets its pictures all the same.
func TestLostNotesGetsItsPictures(t *testing.T) {
	app := func(id string, permissions []string) CatalogEntry {
		return CatalogEntry{ID: id, Name: "Game", Description: "A game", Author: "A", Category: "games", Version: "1.0.0",
			ReleaseTag: "v1.0.0", Asset: "game.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: permissions}
	}
	store, _ := json.Marshal(Catalog{Schema: 1, Apps: []CatalogEntry{app("community.game", []string{})}})
	notes, _ := json.Marshal(map[string]any{"schema": 1, "app": app(NotesID, []string{"audio", "controller", "storage"}),
		"signature": base64.StdEncoding.EncodeToString(make([]byte, 64))})
	s := &CatalogService{AllowNotes: func() bool { return true }, Client: &http.Client{Transport: fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case CatalogURL:
			return fakeResponse(200, store), nil
		case notesCatalogURL:
			return fakeResponse(200, notes), nil
		case previewIndexURL:
			return fakeResponse(200, []byte(`{"schema":1,"apps":{"`+NotesID+`":["0123456789abcdef"]}}`)), nil
		}
		return fakeResponse(404, nil), nil
	})}}
	catalog, err := s.Cached(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if entry, found := catalog.Find(NotesID); !found || len(entry.Previews) != 1 {
		t.Fatalf("found=%v %+v", found, entry.Previews)
	}
}
