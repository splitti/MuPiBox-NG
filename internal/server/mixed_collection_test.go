package server

import (
	"context"
	"net/http"
	"testing"

	"mupibox/internal/store"
)

func TestMixedCollectionLocalAndSpotifyPreserveTargets(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	local, root := localBrowseFixture(t)
	api.Library = local.Library
	api.MusicDir = root
	nav := store.Navigation{Categories: []store.Category{{
		ID: "stories", Labels: map[string]string{"de": "Hörspiele"}, SortMode: "manual",
		Rows: []store.Row{
			{ID: "nemo", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf", Labels: map[string]string{"de": "Findet Nemo"}},
			{ID: "dorie", Provider: "spotify", Labels: map[string]string{"de": "Findet Dorie"}},
			{ID: "nemos-adventures", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["nemo","dorie"]`, Labels: map[string]string{"de": "Nemos Abenteuer"}, Collection: true, SortMode: "manual"},
		},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "dorie", ProviderType: "playlist", ProviderID: "play1",
		ProviderURI: "spotify:playlist:play1", ProviderName: "Findet Dorie",
	}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 {
		t.Fatalf("referenced source rows must be hidden from home: %#v", home)
	}
	card := home.Categories[0].Rows[0].Items
	if len(card) != 1 || card[0].Title != "Nemos Abenteuer" || card[0].Kind != "media-collection" ||
		card[0].CollectionBrowse == nil || !card[0].OfflineAvailable || card[0].Requires != "offline" {
		t.Fatalf("incorrect mixed collection cover or offline availability: %#v", card)
	}
	children := api.collectionChildren("nemos-adventures")
	if children.Total != 2 {
		t.Fatalf("want two media items, got %#v", children)
	}
	if children.Items[0].Title != "Das Dorf" || children.Items[0].LocalBrowse == nil {
		t.Fatalf("lost local browse target: %#v", children.Items[0])
	}
	if children.Items[1].Title != "Findet Dorie" || children.Items[1].SpotifyPlayURI != "spotify:playlist:play1" || children.Items[1].Requires != "spotify" {
		t.Fatalf("lost Spotify playback target: %#v", children.Items[1])
	}
	// The QML browse view uses the generic content API, not collectionChildren.
	generic, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "collection", Type: "collection", ID: "nemos-adventures"})
	if err != nil {
		t.Fatal(err)
	}
	if generic.Total != 2 || len(generic.Items) != 2 ||
		generic.Items[0].BrowseTarget == nil || generic.Items[0].BrowseTarget.Provider != "local-library" ||
		generic.Items[1].PlaybackTarget == nil || generic.Items[1].PlaybackTarget.Provider != "spotify" ||
		generic.Items[1].Requires != "spotify" || !generic.Items[1].CollectionItem {
		t.Fatalf("generic browse lost provider-specific children: %#v", generic)
	}
	// Removing the collection must make the original sources visible again.
	nav.Categories[0].Rows = nav.Categories[0].Rows[:2]
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	home = api.Home()
	if len(home.Categories[0].Rows) != 2 {
		t.Fatalf("sources did not reappear after removing collection: %#v", home)
	}
}

func TestMixedCollectionDefensivelyIgnoresMissingAndNestedMembers(t *testing.T) {
	api, _ := localBrowseFixture(t)
	api.HomeConfig = HomeConfig{Categories: []HomeCategoryConfig{{
		ID: "stories", Rows: []HomeRowConfig{
			{ID: "local", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf"},
			{ID: "nested", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["local"]`, Collection: true},
			{ID: "group", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["missing","group","nested","local","local"]`, Collection: true},
		},
	}}}
	items := api.mixedCollectionItems(api.HomeConfig.Categories[0].Rows[2])
	if len(items) != 2 || items[0].CollectionBrowse == nil || items[0].CollectionBrowse.RowID != "nested" || items[1].LocalBrowse == nil {
		t.Fatalf("nested collection must be browsable while invalid and duplicate members are ignored: %#v", items)
	}
}

func TestMixedCollectionParentalBlockingKeepsLocalMember(t *testing.T) {
	api, _ := localBrowseFixture(t)
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, BlockedProviders: []string{"spotify"},
	})
	api.Store = db
	nav := store.Navigation{Categories: []store.Category{{
		ID: "stories", Labels: map[string]string{"de": "Hörspiele"}, Rows: []store.Row{
			{ID: "nemo", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf"},
			{ID: "dorie", Provider: "spotify"},
			{ID: "group", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["nemo","dorie"]`, Collection: true, Labels: map[string]string{"de": "Nemos Abenteuer"}},
		},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("mixed collection must remain visible through local member: %#v", home)
	}
	children := api.collectionChildren("group")
	if children.Total != 1 || children.Items[0].Provider != "local-library" {
		t.Fatalf("spotify must not be revealed by collection endpoint under parental block: %#v", children)
	}
}

// Selecting an entire local Hörspiel series inside a mixed collection can
// expose its immediate albums alongside separately mixed Spotify collections,
// without an extra duplicate "Disney Hörspiele" navigation layer.
func TestMixedCollectionCanExpandSelectedLocalFolderInPlace(t *testing.T) {
	api, _ := localBrowseFixture(t)
	api.HomeConfig = HomeConfig{Categories: []HomeCategoryConfig{{
		ID: "stories", Rows: []HomeRowConfig{
			{ID: "local", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf", Collection: true},
			{ID: "nemo", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["leaf"]`, Collection: true, Labels: map[string]string{"de": "Nemos Abenteuer"}},
			{ID: "leaf", Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf/Staffel 1 - Folge 1 - Der Fremde"},
			{ID: "disney", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["local","nemo"]`, Collection: true, Labels: map[string]string{"de": "Disney"}},
		},
	}}}
	children := api.mixedCollectionItems(api.HomeConfig.Categories[0].Rows[3])
	if len(children) != 3 {
		t.Fatalf("two local albums and one nested mix expected, got %d: %+v", len(children), children)
	}
	for i := 0; i < 2; i++ {
		if children[i].Title == "Das Dorf" || children[i].Command.Action != "folder" {
			t.Fatalf("local directory must expand into playable albums, not another folder card: %+v", children[i])
		}
	}
	if children[2].CollectionBrowse == nil || children[2].Title != "Nemos Abenteuer" {
		t.Fatalf("nested mixed folder disappeared: %+v", children[2])
	}
	// Unticking the checkbox restores the single local directory card.
	api.HomeConfig.Categories[0].Rows[0].Collection = false
	children = api.mixedCollectionItems(api.HomeConfig.Categories[0].Rows[3])
	if len(children) != 2 || children[0].Title != "Das Dorf" || children[0].LocalBrowse == nil {
		t.Fatalf("collapsed local directory selection should remain browsable: %+v", children)
	}
}
