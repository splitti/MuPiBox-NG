package server

import "testing"

func TestSingleBrowseCollectionOpensChildDirectly(t *testing.T) {
	for _, tc := range []struct {
		name, provider, sourceType, sourceRef, wantProvider, wantType string
	}{
		{"podcast feed", "podcast", "feed", "https://example.com/feed.xml", "podcast", "feed"},
		{"ARD Sounds show", "ard-sounds", "show", ardTestShow, "ard-sounds", "show"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := HomeRowConfig{
				ID: "one", Labels: map[string]string{"de": "Mein eigener Name"},
				Provider: tc.provider, SourceType: tc.sourceType, SourceRef: tc.sourceRef, Collection: true,
			}
			api := &API{HomeConfig: HomeConfig{Categories: []HomeCategoryConfig{{
				ID: "podcasts", Rows: []HomeRowConfig{row},
			}}}}
			home := api.Home()
			if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
				t.Fatalf("unexpected Home: %#v", home)
			}
			item := home.Categories[0].Rows[0].Items[0]
			if item.Title != "Mein eigener Name" || item.Kind != "media-collection" {
				t.Fatalf("collection identity was lost: %#v", item)
			}
			if item.CollectionBrowse == nil || item.CollectionBrowse.RowID != row.ID {
				t.Fatalf("collection compatibility/RFID target was lost: %#v", item)
			}
			if item.BrowseTarget == nil || item.BrowseTarget.Provider != tc.wantProvider || item.BrowseTarget.Type != tc.wantType {
				t.Fatalf("expected direct provider browse instead of redundant collection browse: %#v", item.BrowseTarget)
			}
			if tc.provider == "podcast" && item.BrowseTarget.ID != tc.sourceRef {
				t.Fatalf("podcast target lost feed URL: %#v", item.BrowseTarget)
			}
			if api.collectionChildren(row.ID).Total != 1 {
				t.Fatal("collection endpoint should still expose its original child")
			}
		})
	}
}

func TestCollectionWithMultipleOrUnbrowsableItemsKeepsSelection(t *testing.T) {
	api := &API{}
	row := HomeRowConfig{ID: "selected", Labels: map[string]string{"de": "Meine Sammlung"}, Provider: "podcast", Collection: true}
	browse := HomeItem{
		Capabilities: MediaCapabilities{CanBrowse: true},
		BrowseTarget: &ContentBrowseTarget{Provider: "podcast", Type: "feed", ID: "https://example.com/feed.xml"},
	}
	for _, tc := range []struct {
		name  string
		items []HomeItem
	}{
		{"multiple browse items", []HomeItem{browse, browse}},
		{"single playable item", []HomeItem{{Kind: "radio-station", PlaybackTarget: &PlaybackTarget{Provider: "radio", Type: "radio-station", ID: "1"}}}},
		{"empty collection", []HomeItem{}},
		{"unresolved browse", []HomeItem{{Capabilities: MediaCapabilities{CanBrowse: true}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := api.collectionHomeItem(row, tc.items)
			if card.BrowseTarget == nil || card.BrowseTarget.Provider != "collection" || card.BrowseTarget.ID != row.ID {
				t.Fatalf("collection browse must remain for this case: %#v", card.BrowseTarget)
			}
			if card.PlaybackTarget != nil {
				t.Fatalf("collection must never auto-play: %#v", card.PlaybackTarget)
			}
		})
	}
}
