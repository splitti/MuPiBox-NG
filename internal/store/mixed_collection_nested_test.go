package store

import (
	"strings"
	"testing"
)

func TestMixedCollectionNestedGraphValidAndInvalid(t *testing.T) {
	nav := mixedNav(`["nemo","dorie"]`, "mixed-collection", "rows", true)
	nav.Categories[0].Rows = append(nav.Categories[0].Rows, Row{
		ID: "disney", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["group"]`,
		Collection: true, Labels: map[string]string{"de": "Disney"},
	})
	if err := ValidateNavigation(nav); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.LoadNavigation()
	if err != nil || loaded.Categories[0].Rows[3].SourceRef != `["group"]` {
		t.Fatalf("roundtrip: %v, %+v", err, loaded)
	}
	nav.Categories[0].Rows[2].SourceRef = `["disney"]`
	if err := ValidateNavigation(nav); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle rejection, got %v", err)
	}
	nav.Categories[0].Rows[2].SourceRef = `["nemo","dorie"]`
	parent := "disney"
	for i := 0; i < 8; i++ {
		id := "nested" + string(rune('A'+i))
		nav.Categories[0].Rows = append(nav.Categories[0].Rows, Row{ID: id, Provider: "mixed-collection", SourceType: "rows", SourceRef: "[]", Collection: true, Labels: map[string]string{"de": id}})
		for j := range nav.Categories[0].Rows {
			if nav.Categories[0].Rows[j].ID == parent {
				nav.Categories[0].Rows[j].SourceRef = `["` + id + `"]`
			}
		}
		parent = id
	}
	if err := ValidateNavigation(nav); err == nil || !strings.Contains(err.Error(), "levels") {
		t.Fatalf("expected depth rejection, got %v", err)
	}
}
