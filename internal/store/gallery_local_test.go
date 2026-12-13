package store

import (
	"reflect"
	"testing"
)

func TestGalleryLocalFolderSelectionSeparateAndValidated(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	empty, err := db.LoadGalleryLocalFolders()
	if err != nil || empty.Configured {
		t.Fatalf("initial configuration: %+v %v", empty, err)
	}
	first, err := db.SaveGalleryLocalFolders([]string{"Fotos/Urlaub", "Fotos", "Fotos/Urlaub"})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Configured || !reflect.DeepEqual(first.Paths, []string{"Fotos", "Fotos/Urlaub"}) {
		t.Fatalf("incorrect selected folders: %#v", first)
	}
	for _, bad := range []string{".", "../etc", "/etc", "Fotos/../etc", "Fotos//Urlaub",
		"Fotos/.private", "Fotos/", " Fotos", "Fotos\\outside"} {
		if _, err := db.SaveGalleryLocalFolders([]string{bad}); err == nil {
			t.Errorf("accepted unsafe local folder %q", bad)
		}
	}
	saved, err := db.LoadGalleryLocalFolders()
	if err != nil || !reflect.DeepEqual(saved, first) {
		t.Fatalf("invalid write changed settings: %+v %v", saved, err)
	}
	cleared, err := db.SaveGalleryLocalFolders([]string{})
	if err != nil || !cleared.Configured || len(cleared.Paths) != 0 {
		t.Fatalf("clearing folder selection failed: %+v %v", cleared, err)
	}
}
