package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func TestLegacyCommunityMigrationInstallsMissingOfflineAndPreservesExisting(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80},
		Services:        store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true, AllowedGames: []string{"memory", "cover-memory"}}, Piano: store.PianoServiceSettings{Enabled: true}, ColoringBook: store.ColoringBookServiceSettings{Enabled: true}},
		ParentalControl: store.ParentalControlSettings{GameUnrestrictedApps: []string{"builtin.memory", "builtin.cover-memory"}, BlockedProviders: []string{"piano"}}})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "mixed", Labels: map[string]string{"de": "Spiele"}, Rows: []store.Row{
		{ID: "old", Provider: "games"}, {ID: "piano", Provider: "piano"}, {ID: "paint", Provider: "coloring-book"}, {ID: "music", Provider: "local-library", SourceType: "library"},
	}}}}); err != nil {
		t.Fatal(err)
	}
	m := &pluginapps.Manager{Root: t.TempDir()}
	if err = m.InstallLegacySeed("official.klang-memory"); err != nil {
		t.Fatal(err)
	}
	if err = m.SetEnabled("official.klang-memory", false); err != nil {
		t.Fatal(err)
	}
	if err = m.StorageSet("official.klang-memory", "best", json.RawMessage("9")); err != nil {
		t.Fatal(err)
	}
	if err = migrateLegacyCommunityApps(db, m); err != nil {
		t.Fatal(err)
	}
	apps, err := m.List()
	if err != nil || len(apps) != 4 {
		t.Fatalf("apps=%+v err=%v", apps, err)
	}
	for _, id := range []string{"official.cover-memory", "community.mupi-klavier", "official.mupi-malbuch"} {
		app, e := m.Lookup(id)
		if e != nil || !app.Enabled {
			t.Fatalf("%s missing/disabled: %v", id, e)
		}
	}
	old, _ := m.Lookup("official.klang-memory")
	if old.Enabled {
		t.Fatal("parent-disabled app was reenabled")
	}
	val, err := m.StorageGet(old.ID, "best")
	if err != nil || string(val) != "9" {
		t.Fatal("existing score lost")
	}
	got, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Services.Games.Enabled || got.Services.Piano.Enabled || got.Services.ColoringBook.Enabled || !got.Services.CommunityApps.Enabled {
		t.Fatalf("migration service flags wrong: %+v", got.Services)
	}
	if strings.Join(got.ParentalControl.GameUnrestrictedApps, ",") != "official.cover-memory,official.klang-memory" {
		t.Fatalf("time exemptions lost: %v", got.ParentalControl.GameUnrestrictedApps)
	}
	nav, err := db.LoadNavigation()
	if err != nil || len(nav.Categories) != 1 || len(nav.Categories[0].Rows) != 1 || nav.Categories[0].Rows[0].ID != "music" {
		t.Fatalf("unrelated navigation changed: %+v %v", nav, err)
	}
	if err = m.Remove("official.cover-memory"); err != nil {
		t.Fatal(err)
	}
	if err = migrateLegacyCommunityApps(db, m); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Lookup("official.cover-memory"); !os.IsNotExist(err) {
		t.Fatal("uninstalled app was restored")
	}
}

func TestLegacyMigrationDoesNotUnlockOtherCommunityApps(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{Piano: store.PianoServiceSettings{Enabled: true}, CommunityApps: &store.CommunityAppsServiceSettings{Enabled: false}}})
	if _, err = db.EnsureBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	m := &pluginapps.Manager{Root: t.TempDir()}
	if _, err = m.Install(examplePluginPayload(t), []string{"storage", "controller"}); err != nil {
		t.Fatal(err)
	}
	if err = migrateLegacyCommunityApps(db, m); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ = db.LoadBoxSettings()
	if cfg.Services.CommunityApps.Enabled {
		t.Fatal("unrelated previously locked apps unlocked")
	}
	if _, err = m.Lookup("community.mupi-klavier"); err != nil {
		t.Fatal(err)
	}
}

func TestPluginColoringPagesLocalOnlyAndRevocable(t *testing.T) {
	api, m := sdkTestFixture(t, []string{"coloring-pages"})
	dir := t.TempDir()
	api.ColoringPagesDir = dir
	orig := writeColoringTestPNG(t, filepath.Join(dir, "Mein_Bild.png"))
	writeColoringTestPNG(t, filepath.Join(dir, "coloring.png"))
	outside := filepath.Join(t.TempDir(), "secret.png")
	writeColoringTestPNG(t, outside)
	if err := os.Symlink(outside, filepath.Join(dir, "escape.png")); err != nil {
		t.Fatal(err)
	}
	token, err := pluginTouchTokens.new("community.tictactoe")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, payload, host, tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://"+host+"/bridge", strings.NewReader(`{"method":"`+method+`","payload":`+payload+`}`))
		req.RemoteAddr = "127.0.0.1:123"
		req.Header.Set("X-MuPiBox-Touch-Session", tok)
		w := httptest.NewRecorder()
		api.handlePluginAppBridge(w, req, m, "community.tictactoe")
		return w
	}
	for _, bad := range [][2]string{{"example.com", token}, {"127.0.0.1:8090", ""}} {
		if w := call("coloring.list", "{}", bad[0], bad[1]); w.Code != 403 {
			t.Fatalf("unauthorized %d", w.Code)
		}
	}
	w := call("coloring.list", "{}", "127.0.0.1:8090", token)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Mein_Bild.png") || strings.Contains(w.Body.String(), "escape.png") || strings.Contains(w.Body.String(), "coloring.png") {
		t.Fatalf("list scope wrong: %d %s", w.Code, w.Body)
	}
	for _, name := range []string{"../secret.png", "escape.png", "coloring.png"} {
		payload, _ := json.Marshal(map[string]string{"id": name})
		if w := call("coloring.get", string(payload), "127.0.0.1:8090", token); w.Code == 200 {
			t.Fatal("invalid page accessible")
		}
	}
	w = call("coloring.get", `{"id":"Mein_Bild.png"}`, "127.0.0.1:8090", token)
	if w.Code != 200 {
		t.Fatalf("get=%d %s", w.Code, w.Body)
	}
	var out map[string]string
	if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(out["image"], "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, white := img.At(0, 0).RGBA()
	_, _, _, black := img.At(1, 0).RGBA()
	if white != 0 || black != 65535 {
		t.Fatal("outline transparency wrong")
	}
	after, err := os.ReadFile(filepath.Join(dir, "Mein_Bild.png"))
	if err != nil || !bytes.Equal(orig, after) {
		t.Fatal("original modified")
	}
	if _, err = m.AppPermissionGrantsSet("community.tictactoe", "coloring-pages", false); err != nil {
		t.Fatal(err)
	}
	if w = call("coloring.list", "{}", "127.0.0.1:8090", token); w.Code != 403 {
		t.Fatal("revocation ignored")
	}
}

func TestLegacyProviderRoutesAreNoLongerPublic(t *testing.T) {
	api, db := enabledColoringBookAPI(t)
	defer db.Close()
	for _, p := range []string{"/api/coloring-book/templates", "/api/games/cover-memory", "/api/piano/note", "/api/games/note"} {
		r := httptest.NewRequest("GET", p, nil)
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, r)
		if w.Code == 200 {
			t.Fatalf("retired route exposed: %s", p)
		}
	}
}
