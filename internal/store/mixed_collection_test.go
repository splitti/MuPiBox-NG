package store

import (
	"strings"
	"testing"
)

func mixedNav(ids, provider, kind string, collected bool) Navigation {
	return Navigation{Categories: []Category{{
		ID: "audio", Labels: map[string]string{"de": "Hörspiele"},
		Rows: []Row{
			{ID: "nemo", Provider: "local-library", SourceType: "path", SourceRef: "Findet Nemo"},
			{ID: "dorie", Provider: "spotify", Labels: map[string]string{"de": "Findet Dorie"}},
			{ID: "group", Provider: provider, Labels: map[string]string{"de": "Nemos Abenteuer"}, SourceType: kind, SourceRef: ids, Collection: collected},
		},
	}}}
}

func TestMixedCollectionNavigationRoundTrip(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := mixedNav(`["nemo","dorie"]`, "mixed-collection", "rows", true)
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	row := loaded.Categories[0].Rows[2]
	if row.Provider != "mixed-collection" || row.SourceType != "rows" || row.SourceRef != `["nemo","dorie"]` || !row.Collection {
		t.Fatalf("round trip changed collection: %#v", row)
	}
}

func TestMixedCollectionNavigationRejectsInvalidMembers(t *testing.T) {
	for _, tc := range []struct {
		name, ids, kind string
		collected       bool
	}{
		{"bad-json", "{", "rows", true},
		{"bad-type", `["nemo"]`, "path", true},
		{"not-collection", `["nemo"]`, "rows", false},
		{"missing", `["missing"]`, "rows", true},
		{"duplicate", `["nemo","nemo"]`, "rows", true},
		{"recursive", `["group"]`, "rows", true},
		{"bad-id", `["invalid/path"]`, "rows", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nav := mixedNav(tc.ids, "mixed-collection", tc.kind, tc.collected)
			if err := ValidateNavigation(nav); err == nil || !strings.Contains(err.Error(), "mixed collection") {
				t.Fatalf("expected mixed-collection error, got %v", err)
			}
		})
	}
	nav := mixedNav(`[]`, "mixed-collection", "rows", true)
	if err := ValidateNavigation(nav); err != nil {
		t.Fatalf("empty collection must be editable: %v", err)
	}
	nav.Categories = append(nav.Categories, Category{ID: "other", Rows: []Row{{ID: "other-row", Provider: "spotify"}}})
	nav.Categories[0].Rows[2].SourceRef = `["other-row"]`
	if err := ValidateNavigation(nav); err == nil {
		t.Fatal("cross-category collection must be rejected")
	}
}
