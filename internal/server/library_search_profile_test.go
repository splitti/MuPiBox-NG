package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func searchNames(t *testing.T, api *API, query string) string {
	t.Helper()
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/search?q="+url.QueryEscape(query), "")
	if w.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", query, w.Code, w.Body.String())
	}
	var data struct {
		Items []ProviderContentItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(data.Items))
	for _, item := range data.Items {
		names = append(names, item.DisplayName)
	}
	return strings.Join(names, "|")
}

// A profile that only sees some media rows on Home must not find the
// remaining ones through the search.
func TestMediaSearchHonoursProfileRestrictions(t *testing.T) {
	api, db := radioTestAPI(t)
	enableLibrarySearchTest(t, db)
	kidsRef, err := store.NASSourceRef("example", "kids")
	if err != nil {
		t.Fatal(err)
	}
	parentsRef, err := store.NASSourceRef("example", "parents")
	if err != nil {
		t.Fatal(err)
	}
	row := func(id, provider, sourceType, ref string) store.Row {
		return store.Row{ID: id, Provider: provider, SourceType: sourceType, SourceRef: ref}
	}
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "media", Labels: map[string]string{"de": "Medien"}, Rows: []store.Row{
		row("kids", "local-library", "path", "Kinder"),
		row("everything", "local-library", "", ""),
		row("nas-kids", "nas-library", "path", kidsRef),
		row("sp-kids", "spotify", "", ""),
		row("sp-parents", "spotify", "", ""),
	}}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveNASMounts([]store.NASMount{{ID: "example", Name: "NAS", Server: "nas.invalid", Share: "media", AuthMode: "guest", MediaPaths: []string{"kids", "parents"}}}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	track := func(dir, title string) []library.Track {
		return []library.Track{{Title: title, Path: filepath.Join(root, dir, title+".mp3")}}
	}
	mixed := append(track("Kinder/Drachen", "Eins"), track("Eltern/Drachen", "Zwei")...)
	api.Library = &library.Library{Root: root, Folders: []library.Folder{
		{ID: "l1", Name: "Drachen Kinder", Relative: "Kinder/Drachen", Tracks: append(track("Kinder/Drachen", "Eins"), track("Kinder/Drachen", "Zugabe")...)},
		{ID: "l2", Name: "Drachen Eltern", Relative: "Eltern/Drachen", Tracks: track("Eltern/Drachen", "Zwei")},
		{ID: "l3", Name: "Drachen Nachbar", Relative: "Kinder2/Drachen", Tracks: track("Kinder2/Drachen", "Drei")},
		{ID: "n1", Name: "Drachen NAS Kinder", Source: kidsRef, Tracks: []library.Track{{Title: "Vier"}}},
		{ID: "n2", Name: "Drachen NAS Eltern", Source: parentsRef, Tracks: []library.Track{{Title: "Fuenf"}}},
	}, Metadata: library.MetadataIndex{
		Artists: []library.MetadataArtist{{ID: "ma", Name: "Drachen Band"}},
		Series:  []library.MetadataSeries{{ID: "ms", Name: "Drachen Serie"}},
		Albums: []library.MetadataAlbum{
			{ID: "a1", Name: "Drachen Album Kinder", FolderID: "v1"},
			{ID: "a2", Name: "Drachen Album Gemischt", FolderID: "v2"},
		},
		Playable: map[string]library.Folder{
			"v1": {ID: "v1", Tracks: track("Kinder/Drachen", "Eins")},
			"v2": {ID: "v2", Tracks: mixed},
		},
	}}
	artist := func(rowID, id, name string) store.SpotifyContentItem {
		item, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: rowID, ProviderType: "artist", ProviderID: id, ProviderURI: "spotify:artist:" + id, ProviderName: name, DisplayName: name})
		if err != nil {
			t.Fatal(err)
		}
		api.saveCrawl(id, artistCrawl{Albums: []spotify.CatalogAlbum{{ID: "alb" + id, URI: "spotify:album:alb" + id, Name: "Drachen von " + name}}})
		return item
	}
	kidsArtist := artist("sp-kids", "k1", "Kiki")
	artist("sp-kids", "k2", "Koko")
	artist("sp-parents", "p1", "Papa")

	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	runtime.Profiles = map[string]store.ParentalProfile{
		"rows":  store.NormalizeParentalProfile(store.ParentalProfile{Name: "Rows", LibraryRestricted: true, LibraryRows: []string{"kids", "nas-kids", "sp-kids"}}),
		"none":  store.NormalizeParentalProfile(store.ParentalProfile{Name: "None", LibraryRestricted: true}),
		"music": store.NormalizeParentalProfile(store.ParentalProfile{Name: "Music", SpotifyRestricted: true, SpotifyItems: []string{kidsArtist.ID}}),
		"local": store.NormalizeParentalProfile(store.ParentalProfile{Name: "Local", LibraryRestricted: true, LibraryRows: []string{"everything"}}),
	}
	if err := db.SaveParentalRuntime(runtime); err != nil {
		t.Fatal(err)
	}

	all := []string{"Drachen Kinder", "Drachen Eltern", "Drachen Nachbar", "Drachen NAS Kinder", "Drachen NAS Eltern", "Drachen Band",
		"Drachen Serie", "Drachen Album Kinder", "Drachen Album Gemischt", "Drachen von Kiki", "Drachen von Koko", "Drachen von Papa"}
	cases := []struct {
		profile string
		want    []string
	}{
		{"", all},
		{"rows", []string{"Drachen Kinder", "Drachen NAS Kinder", "Drachen Album Kinder", "Drachen von Kiki", "Drachen von Koko"}},
		{"none", nil},
		{"music", append(append([]string{}, all[:9]...), "Drachen von Kiki")},
		{"local", []string{"Drachen Kinder", "Drachen Eltern", "Drachen Nachbar", "Drachen Band", "Drachen Serie", "Drachen Album Kinder", "Drachen Album Gemischt"}},
	}
	for _, tc := range cases {
		if _, err := api.changeParentProfile(parentProfileInput{Action: "select", ID: tc.profile}); err != nil {
			t.Fatal(err)
		}
		got := "|" + searchNames(t, api, "Drachen") + "|"
		want := map[string]bool{}
		for _, name := range tc.want {
			want[name] = true
		}
		for _, name := range all {
			if found := strings.Contains(got, "|"+name+"|"); found != want[name] {
				t.Errorf("profile %q: %q found=%v want=%v", tc.profile, name, found, want[name])
			}
		}
	}
	if _, err := api.changeParentProfile(parentProfileInput{Action: "select", ID: "rows"}); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/library/nas/sources", "")
	if body := w.Body.String(); !strings.Contains(body, kidsRef) || strings.Contains(body, parentsRef) {
		t.Errorf("NAS sources ignore the profile: %s", body)
	}
}
