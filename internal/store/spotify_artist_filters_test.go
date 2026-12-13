package store

import "testing"

func TestSpotifyArtistExclusionsPersistAcrossOpen(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ReplaceHiddenSpotifyArtistAlbums("artist1", []string{"album1", "ctx-key1", "album1"}); err != nil {
		t.Fatal(err)
	}
	hidden, err := db.HiddenSpotifyArtistAlbums("artist1")
	if err != nil || len(hidden) != 2 || !hidden["album1"] || !hidden["ctx-key1"] {
		t.Fatalf("hidden %v, %v", hidden, err)
	}
	other, err := db.HiddenSpotifyArtistAlbums("artist2")
	if err != nil || len(other) != 0 {
		t.Fatalf("isolation %v, %v", other, err)
	}
	if err := db.ReplaceHiddenSpotifyArtistAlbums("artist1", []string{}); err != nil {
		t.Fatal(err)
	}
	empty, err := db.HiddenSpotifyArtistAlbums("artist1")
	if err != nil || len(empty) != 0 {
		t.Fatalf("remove %v %v", empty, err)
	}
}
