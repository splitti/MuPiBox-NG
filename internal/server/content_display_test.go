package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

// testPlayer builds a minimal simulated Player so handlers that read
// a.Player.Status() (e.g. GET /api/info) don't nil-panic in tests that
// otherwise only care about Store-backed settings.
func testPlayer(t *testing.T) *core.Controller {
	t.Helper()
	p, err := core.New(&library.Library{}, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// TestInfoExposesContentDisplaySettings is the Phase 11 (ROADMAP.md §15.1)
// end-to-end check that a persisted content_display setting actually
// reaches the unauthenticated GET /api/info response the native QML UI
// reads at startup (see Main.qml's refreshInfo()), not just that the store
// layer validates/normalizes it correctly (see store.TestContentDisplaySettings).
func TestInfoExposesContentDisplaySettings(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})
	settings.ContentDisplay = store.ContentDisplaySettings{
		ClassicHome:       true,
		ClassicCategories: map[string]string{"kids": "animal"},
		Mode:              "coverflow",
		SearchEnabled:     true,
		Overrides:         map[string]string{"playlists": "vertical"},
	}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db, Player: testPlayer(t)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/info", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var info struct {
		ContentDisplay store.ContentDisplaySettings `json:"content_display"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.ContentDisplay.ClassicHome || info.ContentDisplay.ClassicCategories["kids"] != "animal" {
		t.Fatal("classic category selection missing from info")
	}
	if !info.ContentDisplay.SearchEnabled {
		t.Fatal("enabled media search not exposed in /api/info")
	}
	if info.ContentDisplay.Mode != "coverflow" {
		t.Fatalf("expected content_display.mode=coverflow in /api/info, got %q", info.ContentDisplay.Mode)
	}
	if info.ContentDisplay.Overrides["playlists"] != "vertical" {
		t.Fatalf("expected content_display.overrides.playlists=vertical in /api/info, got %#v", info.ContentDisplay.Overrides)
	}
}

// TestAdminSettingsRoundtripsContentDisplay checks the generic
// PUT/GET /api/admin/settings passthrough (server.go) persists
// content_display like any other BoxSettings field, and rejects an invalid
// mode the same way it already rejects other invalid settings.
func TestAdminSettingsRoundtripsContentDisplay(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t)}
	handler := api.Handler()

	getW := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	if getW.Code != 200 {
		t.Fatalf("GET status=%d body=%s", getW.Code, getW.Body.String())
	}
	var current store.BoxSettings
	if err := json.Unmarshal(getW.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.ContentDisplay.ClassicHome {
		t.Fatal("classic mode must be opt-in")
	}
	current.ContentDisplay = store.ContentDisplaySettings{Mode: "horizontal", SearchEnabled: true, Overrides: map[string]string{"radio": "vertical"}, ClassicHome: true, ClassicLayout: "three", CategoryCards: true, CategoryCardsLayout: "stage", ClassicSymbolRail: "right", ClassicSymbolRailOnly: true, ParentHoldSeconds: 7, ClassicCategories: map[string]string{"music": "star", "stories": "book"}, ClassicHiddenCategories: map[string]bool{"radio": true}}
	body, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	putW := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(body))
	if putW.Code != 200 {
		t.Fatalf("PUT status=%d body=%s", putW.Code, putW.Body.String())
	}

	stored, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("LoadBoxSettings: ok=%v err=%v", ok, err)
	}
	if stored.ContentDisplay.Mode != "horizontal" || !stored.ContentDisplay.SearchEnabled || stored.ContentDisplay.Overrides["radio"] != "vertical" {
		t.Fatalf("content_display did not persist through PUT /api/admin/settings: %#v", stored.ContentDisplay)
	}

	if stored.ContentDisplay.ClassicSymbolRail != "right" || !stored.ContentDisplay.ClassicSymbolRailOnly || stored.ContentDisplay.ClassicLayout != "three" || stored.ContentDisplay.ParentHoldSeconds != 7 || !stored.ContentDisplay.ClassicHome || stored.ContentDisplay.ClassicCategories["music"] != "star" || stored.ContentDisplay.ClassicCategories["stories"] != "book" {
		t.Fatal("classic category choices did not survive the admin save")
	}
	if !stored.ContentDisplay.CategoryCards || stored.ContentDisplay.CategoryCardsLayout != "stage" {
		t.Fatalf("category cards not kept: %+v", stored.ContentDisplay)
	}
	if !stored.ContentDisplay.ClassicHiddenCategories["radio"] {
		t.Fatal("hidden category did not persist")
	}
	current.ContentDisplay.ClassicHiddenCategories = map[string]bool{}
	emptyHidden, _ := json.Marshal(current)
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(emptyHidden)); w.Code != 200 {
		t.Fatalf("explicit empty hidden map: %d", w.Code)
	}
	stored, _, err = db.LoadBoxSettings()
	if err != nil || stored.ContentDisplay.ClassicHiddenCategories == nil || len(stored.ContentDisplay.ClassicHiddenCategories) != 0 {
		t.Fatal("empty map must not revert to legacy filtering")
	}
	current.ContentDisplay.ClassicHiddenCategories = map[string]bool{"radio": false}
	invalidHidden, _ := json.Marshal(current)
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(invalidHidden)); w.Code != 400 {
		t.Fatalf("invalid hidden map accepted: %d", w.Code)
	}
	current.ContentDisplay.ClassicHiddenCategories = map[string]bool{}
	current.ContentDisplay.ClassicSymbolRail = "diagonal"
	invalidRail, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(invalidRail)); w.Code != 400 {
		t.Fatalf("unknown rail accepted: %d", w.Code)
	}
	current.ContentDisplay.ClassicSymbolRail = "right"
	current.ContentDisplay.ClassicCategories["stories"] = "unknown"
	badSymbol, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(badSymbol)); w.Code != 400 {
		t.Fatalf("unknown symbol status=%d", w.Code)
	}
	current.ContentDisplay.ClassicCategories["stories"] = "book"
	current.ContentDisplay.Mode = "not-a-mode"
	invalidBody, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	invalidW := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(invalidBody))
	if invalidW.Code == 200 {
		t.Fatalf("expected an invalid content_display.mode to be rejected, got status=%d", invalidW.Code)
	}
}
