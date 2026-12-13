package store

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestAdminFavoritesPersistSeparately(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want := []string{"box/theme", "hardware/rfid", "maintenance/updates", "providers/spotify"}
	if err := db.SaveAdminFavorites(want); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadAdminFavorites()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if err := db.SaveAdminFavorites([]string{}); err != nil {
		t.Fatal(err)
	}
	got, err = db.LoadAdminFavorites()
	if err != nil || len(got) != 0 {
		t.Fatalf("clear failed: %v %v", got, err)
	}
}
func TestAdminFavoriteValidation(t *testing.T) {
	for _, items := range [][]string{
		{"box/theme", "box/theme"},
		{"quick"}, {"settings/appearance"}, {"../etc/passwd"},
		{"providers/<script>"}, {"box/theme; rm"}, make([]string, 25),
	} {
		if err := ValidateAdminFavorites(items); err == nil {
			t.Errorf("accepted %q", items)
		}
	}
}
