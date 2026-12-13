package server

import (
	"encoding/json"
	"testing"

	"mupibox/internal/store"
)

func TestFavoritesDoNotForceResumeRestartIncludingLegacyStoredItems(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	items := []HomeItem{
		{ID: "audible", Title: "Audiobook", Provider: "audible",
			PlaybackTarget: &PlaybackTarget{Provider: "audible", Type: "audible-book", ID: "ASIN", Restart: true}},
		{ID: "podcast", Title: "Podcast", Provider: "podcast",
			PlaybackTarget: &PlaybackTarget{Provider: "podcast", Type: "podcast-episode", ID: "episode", ContextURI: "https://example.org/feed", Restart: true}},
		{ID: "local", Title: "Local book", Provider: "local-library",
			PlaybackTarget: &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: "folder", Restart: true}},
	}
	for _, item := range items {
		item.Command.Restart = true
		normalized, err := cleanFavorite(item)
		if err != nil {
			t.Fatal(err)
		}
		if normalized.PlaybackTarget.Restart || normalized.Command.Restart {
			t.Fatalf("new favorite unexpectedly restarts: %+v", normalized)
		}

		// Simulate an existing alpha.44 database: old entries persist their
		// Restart=true flag. The new reader must ignore that legacy flag.
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ToggleMediaFavorite(favoriteKey(item), string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	favorites, _, err := (&API{Store: db}).favoriteItems()
	if err != nil {
		t.Fatal(err)
	}
	if len(favorites) != len(items) {
		t.Fatalf("expected %d favorites, got %d", len(items), len(favorites))
	}
	for _, item := range favorites {
		if item.Command.Restart || item.PlaybackTarget == nil || item.PlaybackTarget.Restart {
			t.Fatalf("legacy favorite forces restart instead of normal resume: %+v", item)
		}
	}
}
