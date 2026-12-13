package store

import (
	"path/filepath"
	"testing"
)

func TestSpotifyEpisodeMigration29PreservesExistingPlaylist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema28.db")
	before, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	original, e := before.InsertSpotifyContentItem(SpotifyContentItem{RowID: "music", ProviderType: "playlist", ProviderID: "existing", ProviderName: "Original", DisplayName: "Custom", ProviderURI: "spotify:playlist:existing", ArtworkURL: "https://example.invalid/art.jpg", PlaybackSort: "added_desc"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = before.db.Exec("DELETE FROM schema_migrations WHERE version=29"); e != nil {
		t.Fatal(e)
	}
	if e = before.Close(); e != nil {
		t.Fatal(e)
	}
	after, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer after.Close()
	got, found, e := after.GetSpotifyContentItemByID(original.ID)
	if e != nil || !found || got != original {
		t.Fatalf("playlist changed: %+v %+v %v", original, got, e)
	}
	episode, e := after.InsertSpotifyContentItem(SpotifyContentItem{RowID: "music", ProviderType: "episode", ProviderID: "ep", ProviderName: "Episode", ProviderURI: "spotify:episode:ep"})
	if e != nil {
		t.Fatal(e)
	}
	got, found, e = after.GetSpotifyContentItemByID(episode.ID)
	if e != nil || !found || got.ProviderType != "episode" {
		t.Fatal(got, found, e)
	}
}
