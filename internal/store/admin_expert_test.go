package store

import (
	"path/filepath"
	"testing"
)

func TestAdminExpertModeAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	for _, value := range []bool{true, false} {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SaveAdminExpertMode(value, false); err != nil {
			db.Close()
			t.Fatal(err)
		}
		db.Close()
		db, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := db.LoadAdminExpertMode()
		db.Close()
		if err != nil || got == nil || *got != value {
			t.Fatalf("persisted value = %v, err %v, want %v", got, err, value)
		}
	}
}
