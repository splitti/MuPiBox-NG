package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/store"
)

func TestRetiredGamesNeverExposeNativeHomeItem(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
		Services:      store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "apps", Labels: map[string]string{"de": "Apps"},
		Rows: []store.Row{{ID: "games", Labels: map[string]string{"de": "Spiele"}, Provider: "games"}},
	}}}); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db, Player: testPlayer(t)}
	if items := api.homeItemsForRow(HomeRowConfig{Provider: "games"}); len(items) != 0 {
		t.Fatalf("retired native provider exposed: %#v", items)
	}
}

// The QML game slider gets the configured box startup volume from the
// unauthenticated local /api/info endpoint, not a hardcoded 50% value.
func TestGamesInfoIncludesConfiguredStartupVolume(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 23, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/info", "")
	if w.Code != http.StatusOK {
		t.Fatalf("info returned %d: %s", w.Code, w.Body.String())
	}
	var info map[string]any
	if err = json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["games_startup_volume"] != float64(23) {
		t.Fatalf("game start volume should be configured 23, got %v", info["games_startup_volume"])
	}
}
