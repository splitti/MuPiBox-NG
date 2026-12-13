package store

import (
	"path/filepath"
	"testing"
)

func TestAudibleRFIDMigrationKeepsExistingCards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rfid.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.CreateRFIDBinding("", "DEADBEEF", "spotify-album", "old-album")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	queries := []string{
		"CREATE TABLE rfid_bindings_prev(id TEXT PRIMARY KEY,reader_id TEXT,tag_uid TEXT NOT NULL UNIQUE,target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station','ard-sounds-episode')),target_id TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)",
		"INSERT INTO rfid_bindings_prev SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings",
		"DROP TABLE rfid_bindings",
		"ALTER TABLE rfid_bindings_prev RENAME TO rfid_bindings",
		"DELETE FROM schema_migrations WHERE version>=21",
	}
	for _, q := range queries {
		if _, err = tx.Exec(q); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	kept, found, err := s.GetRFIDBindingByTagUID("DEADBEEF")
	if err != nil || !found || kept.ID != old.ID || kept.TargetType != "spotify-album" {
		t.Fatalf("old binding: %#v / %t / %v", kept, found, err)
	}
	if _, err = s.CreateRFIDBinding("", "ABCDEF12", "audible-book", "B012TEST42"); err != nil {
		t.Fatalf("Audible binding failed: %v", err)
	}
}
