package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func createSortEpisodes(t *testing.T, root string) {
	t.Helper()
	for _, episode := range []struct {
		name string
		day  int
	}{
		{"Folge 10", 2},
		{"Folge 1", 1},
		{"Folge 2", 3},
	} {
		file := filepath.Join(root, "Staffel 1", episode.name, "Kapitel.mp3")
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("audio"), 0644); err != nil {
			t.Fatal(err)
		}
		modified := time.Date(2026, time.March, episode.day, 12, 0, 0, 0, time.UTC)
		if err := os.Chtimes(file, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
}

func browseNames(items []nasBrowseItem) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}

func contentNames(items []ProviderContentItem) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}

func TestLocalEpisodeBrowseSortsNaturallyAndByFileDate(t *testing.T) {
	root := t.TempDir()
	createSortEpisodes(t, filepath.Join(root, "Erzählungen"))
	scanned, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: scanned}
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"", []string{"Folge 1", "Folge 2", "Folge 10"}},
		{"manual", []string{"Folge 1", "Folge 2", "Folge 10"}},
		{"alpha_asc", []string{"Folge 1", "Folge 2", "Folge 10"}},
		{"alpha_desc", []string{"Folge 10", "Folge 2", "Folge 1"}},
		{"date_asc", []string{"Folge 1", "Folge 10", "Folge 2"}},
		{"date_desc", []string{"Folge 2", "Folge 10", "Folge 1"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			browse, err := api.localBrowseChildrenSorted("Erzählungen/Staffel 1", tc.mode)
			if err != nil {
				t.Fatal(err)
			}
			if got := browseNames(browse.Items); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("mode %q: got %v, want %v", tc.mode, got, tc.want)
			}
			for _, item := range browse.Items {
				if item.Command == nil || item.Command.Action != "folder" || item.ModifiedAt == "" {
					t.Errorf("lost playback target or file mtime for %#v", item)
				}
			}
		})
	}
}

func TestLocalSortModeSurvivesHomeAndRecursiveBrowse(t *testing.T) {
	root := t.TempDir()
	createSortEpisodes(t, filepath.Join(root, "Erzählungen"))
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"}, SortMode: "manual",
		Rows: []store.Row{{
			ID: "story", Labels: map[string]string{"de": "Erzählungen"},
			Provider: "local-library", SourceType: "path", SourceRef: "Erzählungen", SortMode: "alpha_desc",
		}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: lib}
	card := api.Home().Categories[0].Rows[0].Items[0]
	if card.BrowseTarget == nil || card.BrowseTarget.SortMode != "alpha_desc" {
		t.Fatalf("home browse target lost sort mode: %#v", card.BrowseTarget)
	}
	first, err := api.browseProviderContent(context.Background(), *card.BrowseTarget)
	if err != nil || len(first.Items) != 1 || first.Items[0].BrowseTarget == nil {
		t.Fatalf("root browse: %#v, %v", first, err)
	}
	nested := first.Items[0].BrowseTarget
	if nested.SortMode != "alpha_desc" {
		t.Fatalf("nested folder lost row's sorting: %#v", nested)
	}
	episodes, err := api.browseProviderContent(context.Background(), *nested)
	if err != nil {
		t.Fatal(err)
	}
	if got := contentNames(episodes.Items); !reflect.DeepEqual(got, []string{"Folge 10", "Folge 2", "Folge 1"}) {
		t.Fatalf("recursive local browse ignores saved sort mode: %v", got)
	}
}

func TestLocalCollectionPropagatesSortIntoNestedFolder(t *testing.T) {
	root := t.TempDir()
	createSortEpisodes(t, filepath.Join(root, "Erzählungen"))
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{
		Library: lib,
		HomeConfig: HomeConfig{Categories: []HomeCategoryConfig{{
			ID: "audio", Rows: []HomeRowConfig{{
				ID: "collection", Provider: "local-library", SourceType: "path",
				SourceRef: "Erzählungen", Collection: true, SortMode: "date_desc",
			}},
		}}},
	}
	children := api.collectionChildren("collection")
	if len(children.Items) != 1 || children.Items[0].BrowseTarget == nil ||
		children.Items[0].BrowseTarget.SortMode != "date_desc" {
		t.Fatalf("collection lost configured sort: %#v", children.Items)
	}
}

func TestNASEpisodeBrowseSortsNaturallyAndByFileDate(t *testing.T) {
	local := t.TempDir()
	nas := t.TempDir()
	createSortEpisodes(t, nas)
	ref, err := store.NASSourceRef("home", "Erzählungen")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.ScanWithSources(local, []library.SourceRoot{{ID: ref, Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib}
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"", []string{"Folge 1", "Folge 2", "Folge 10"}},
		{"alpha_desc", []string{"Folge 10", "Folge 2", "Folge 1"}},
		{"date_asc", []string{"Folge 1", "Folge 10", "Folge 2"}},
		{"date_desc", []string{"Folge 2", "Folge 10", "Folge 1"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			resp, err := api.nasBrowseChildrenSorted(ref, "Staffel 1", tc.mode)
			if err != nil {
				t.Fatal(err)
			}
			if got := browseNames(resp.Items); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("mode %q: got %v, want %v", tc.mode, got, tc.want)
			}
		})
	}
	// NAS browse targets retain the sort context across multiple levels.
	first, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{
		Provider: "nas-library", Type: "folder", ID: ref, SortMode: "date_desc",
	})
	if err != nil || len(first.Items) != 1 || first.Items[0].BrowseTarget == nil {
		t.Fatalf("NAS root browse: %#v, %v", first, err)
	}
	next := first.Items[0].BrowseTarget
	if next.SortMode != "date_desc" {
		t.Fatalf("NAS nested sort lost: %#v", next)
	}
	episodes, err := api.browseProviderContent(context.Background(), *next)
	if err != nil {
		t.Fatal(err)
	}
	if got := contentNames(episodes.Items); !reflect.DeepEqual(got, []string{"Folge 2", "Folge 10", "Folge 1"}) {
		t.Fatalf("NAS nested date sort: %v", got)
	}
}

func TestFileDateSortKeepsUnknownLast(t *testing.T) {
	items := []nasBrowseItem{
		{Name: "unknown1"},
		{Name: "new", ModifiedAt: "2026-03-01T00:00:00.000000000Z"},
		{Name: "old", ModifiedAt: "2026-01-01T00:00:00.000000000Z"},
		{Name: "unknown2"},
	}
	sortLibraryBrowseItems(items, "date_desc")
	if got := browseNames(items); !reflect.DeepEqual(got, []string{"new", "old", "unknown1", "unknown2"}) {
		t.Fatalf("unknown date sort: %v", got)
	}
}

func TestLocalSortModeQueryReachesProviderBrowseEndpoint(t *testing.T) {
	root := t.TempDir()
	createSortEpisodes(t, filepath.Join(root, "Erzählungen"))
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib}
	endpoint := "/api/content/browse?provider=local-library&type=folder&path=" +
		url.QueryEscape("Erzählungen/Staffel 1") + "&sort_mode=alpha_desc"
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, endpoint, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var response ProviderContentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if got := contentNames(response.Items); !reflect.DeepEqual(got, []string{"Folge 10", "Folge 2", "Folge 1"}) {
		t.Fatalf("sort_mode query ignored: %v", got)
	}
}

func TestHomeNaturalAlphabeticOrderAndFileDate(t *testing.T) {
	items := []HomeItem{
		{Title: "Folge 10", Provider: "local-library", ModifiedAt: "2026-02-01T00:00:00.000000000Z"},
		{Title: "Folge 1", Provider: "local-library", ModifiedAt: "2026-01-01T00:00:00.000000000Z"},
		{Title: "Folge 2", Provider: "local-library", ModifiedAt: "2026-03-01T00:00:00.000000000Z"},
	}
	sortHomeItems(items, "alpha_asc")
	if items[0].Title != "Folge 1" || items[1].Title != "Folge 2" || items[2].Title != "Folge 10" {
		t.Fatalf("home alpha sorting not natural: %#v", items)
	}
	sortHomeItems(items, "date_desc")
	if items[0].Title != "Folge 2" || items[1].Title != "Folge 10" || items[2].Title != "Folge 1" {
		t.Fatalf("home local file-date sorting: %#v", items)
	}
}
