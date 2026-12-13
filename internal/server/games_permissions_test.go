package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestGameAllowlistPreventsDirectGameRequests(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{
			Enabled: true, AllowedGames: []string{"memory"},
		}},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t)}
	mux := http.NewServeMux()
	api.registerGamesRoutes(mux)
	request := func(method, path, payload string) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		if payload != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := request("GET", "/api/games/controller", ""); code != http.StatusNotFound {
		t.Fatalf("retired native controller endpoint returned %d", code)
	}
	if code := request("POST", "/api/games/audio", `{"action":"start","volume":30}`); code != http.StatusNotFound {
		t.Fatalf("retired native audio endpoint returned %d", code)
	}
	if code := request("POST", "/api/games/note", `{"game":"mupi","note":"C4","volume":0}`); code != http.StatusForbidden {
		t.Errorf("retired native game is allowed: %d", code)
	}
	if code := request("POST", "/api/games/note", `{"game":"memory","note":"C4","volume":0}`); code != http.StatusNoContent {
		t.Errorf("allowed memory game got %d, want 204", code)
	}
	settings.Services.Games.AllowedGames = []string{"cover-memory"}
	if err = db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if code := request("POST", "/api/games/note", `{"game":"memory","note":"C4","volume":0}`); code != http.StatusForbidden {
		t.Errorf("memory not blocked after setting change: %d", code)
	}
	info := ttsRequest(t, api.Handler(), http.MethodGet, "/api/info", "")
	if info.Code != http.StatusOK {
		t.Fatalf("info: %d", info.Code)
	}
	var body struct {
		Games store.GamesServiceSettings `json:"games"`
	}
	if err = json.Unmarshal(info.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Games.Enabled || len(body.Games.AllowedGames) != 0 {
		t.Errorf("/api/info must report retired native games disabled: %#v", body.Games)
	}
	settings.Services.Games.Enabled = false
	if err = db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if code := request("POST", "/api/games/note", `{"game":"mupi","note":"C4","volume":0}`); code != http.StatusConflict {
		t.Errorf("game master switch no longer blocks games: %d", code)
	}
}

func TestGamesLegacyWithoutGameIdentifierFollowsMemoryAllowlist(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	if !api.gameRequestAllowed("") {
		t.Fatal("legacy client blocked despite Memory being allowed")
	}
	cfg.Services.Games.AllowedGames = []string{"cover-memory"}
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if api.gameRequestAllowed("") {
		t.Fatal("legacy client bypassed explicit allowlist")
	}
}
