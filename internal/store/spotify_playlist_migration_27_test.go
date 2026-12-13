package store

import (
	"path/filepath"
	"testing"
)

// Existing alpha databases already used schema migration 22 for admin
// sessions. Playlist ordering must be added by a later migration while
// keeping all existing library data and sessions intact.
func TestSpotifyPlaylistSortMigrationFromAlphaSchema26(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alpha56.db")
	before, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.db.Exec("ALTER TABLE spotify_content_items DROP COLUMN playback_sort"); err != nil {
		t.Fatal(err)
	}
	if _, err := before.db.Exec("DELETE FROM schema_migrations WHERE version>=27"); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	after, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade from alpha schema 26 failed: %v", err)
	}
	item, err := after.InsertSpotifyContentItem(SpotifyContentItem{
		RowID: "music", ProviderType: "playlist", ProviderID: "p1",
		ProviderURI: "spotify:playlist:p1", ProviderName: "Episodes",
		PlaybackSort: "added_desc",
	})
	if err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := after.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='admin_sessions'").Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("admin_sessions lost after migration: count=%d err=%v", sessions, err)
	}
	if err := after.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopening upgraded DB failed: %v", err)
	}
	defer reopened.Close()
	got, ok, err := reopened.GetSpotifyContentItemByID(item.ID)
	if err != nil || !ok || got.PlaybackSort != "added_desc" {
		t.Fatalf("playlist sort lost on reopen: got=%+v ok=%v err=%v", got, ok, err)
	}
}
