package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestParentalGameBudgetIndependentFromListening(t *testing.T) {
	now := time.Date(2026, 11, 23, 18, 0, 0, 0, time.FixedZone("test", 3600))
	day := parentalDayKey(now)
	settings := store.ParentalControlSettings{
		Enabled: true, GameLimitsEnabled: true, DailyLimitsEnabled: true,
		DailyLimitsMinutes:   map[string]int{"mon": 1},
		GameLimitsMinutes:    map[string]int{"mon": 2},
		GameUnrestrictedApps: []string{"builtin.memory", "community.mupi-klavier"},
	}
	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{
		ListeningSeconds: map[string]int64{day: 60},
		GameSeconds:      map[string]int64{day: 119},
	})
	if reason, _ := parentalBaseLockReason(settings, runtime, now); reason != "daily_limit" {
		t.Fatalf("listening budget not exhausted: %q", reason)
	}
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "" {
		t.Fatalf("listening quota wrongly blocks game: %q", reason)
	}
	runtime.GameSeconds[day] = 120
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "game_daily_limit" {
		t.Fatalf("game quota should block: %q", reason)
	}
	if reason := parentalGameReason(settings, runtime, "builtin.memory", now); reason != "" {
		t.Fatalf("approved learning game should be exempt: %q", reason)
	}
	if reason := parentalGameReason(settings, runtime, "community.mupi-klavier", now); reason != "" {
		t.Fatalf("approved learning plugin should be exempt: %q", reason)
	}
	runtime.GameExtensionMinutes[day] = 15
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "" {
		t.Fatalf("game extension did not unlock: %q", reason)
	}
	runtime.GameExtensionMinutes[day] = 0
	runtime.AllowUntil = now.Add(time.Hour).Format(time.RFC3339)
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "game_daily_limit" {
		t.Fatalf("listening override bypassed game quota: %q", reason)
	}
	runtime.QuietNow = true
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "quiet_now" {
		t.Fatalf("global quiet mode must override approved game: %q", reason)
	}
	settings.Enabled = false
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "" {
		t.Fatalf("disabled parental control should preserve old behavior: %q", reason)
	}
	settings.Enabled = true
	settings.GameLimitsEnabled = false
	runtime.QuietNow = false
	runtime.AllowUntil = ""
	if reason := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); reason != "daily_limit" {
		t.Fatalf("legacy listening quota must still apply while feature disabled: %q", reason)
	}
}

func TestParentalGameBudgetZeroMeansUnlimitedAndBlockedProvider(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	settings := store.ParentalControlSettings{Enabled: true, GameLimitsEnabled: true, GameLimitsMinutes: map[string]int{"mon": 0}}
	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{GameSeconds: map[string]int64{parentalDayKey(now): 100000}})
	if got := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); got != "" {
		t.Fatalf("0 should mean unlimited, got %q", got)
	}
	settings.BlockedProviders = []string{"games"}
	if got := parentalGameReason(settings, runtime, "official.mupi-lost-notes", now); got != "games_blocked" {
		t.Fatalf("blocked game provider bypassed: %q", got)
	}
}

func TestParentalGameActivityMeterAndPersistence(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, GameLimitsEnabled: true, GameLimitsMinutes: map[string]int{"sat": 10, "sun": 10},
		GameUnrestrictedApps: []string{"builtin.memory"},
	})
	a := &API{Store: db}
	location := time.FixedZone("test", 3600)
	sat := time.Date(2026, 11, 21, 23, 59, 58, 0, location)
	a.recordGameActivity("official.mupi-lost-notes", sat)
	a.recordGameActivity("official.mupi-lost-notes", sat.Add(2*time.Second))
	a.recordGameActivity("builtin.memory", sat.Add(3*time.Second))
	a.recordGameActivity("builtin.memory", sat.Add(4*time.Second))
	a.recordGameActivity("", sat.Add(5*time.Second))
	loaded, err := db.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.GameSeconds["2026-11-21"]; got != 2 {
		t.Fatalf("old-day game seconds=%d, want 2", got)
	}
	if got := loaded.GameSeconds["2026-11-22"]; got != 1 {
		t.Fatalf("new-day game seconds=%d, want 1", got)
	}
	a.recordGameActivity("official.mupi-lost-notes", sat.Add(10*time.Second))
	a.recordGameActivity("official.mupi-lost-notes", sat.Add(30*time.Second)) // stale host: do not charge
	a.recordGameActivity("", sat.Add(31*time.Second))
	if got := a.parentalRuntimeSnapshot().GameSeconds["2026-11-22"]; got != 2 {
		t.Fatalf("stale session or exit accounting wrong: got %d", got)
	}
}

func TestParentalGameActivityEndpointHostOnly(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, GameLimitsEnabled: true, GameLimitsMinutes: map[string]int{parentalWeekdayKey(time.Now()): 1}})
	a := &API{Store: db}
	handler := a.Handler()
	req := func(addr, host, origin, appID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/parental-control/game-activity", strings.NewReader(`{"app_id":"`+appID+`"}`))
		r.RemoteAddr, r.Host = addr, host
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		handler.ServeHTTP(w, r)
		return w
	}
	if w := req("192.168.249.20:51111", "127.0.0.1:8090", "", "builtin.memory"); w.Code != 403 {
		t.Fatalf("LAN may not post game activity: %d", w.Code)
	}
	if w := req("127.0.0.1:51111", "evil.example", "", "builtin.memory"); w.Code != 403 {
		t.Fatalf("foreign host accepted: %d", w.Code)
	}
	if w := req("127.0.0.1:51111", "127.0.0.1:8090", "null", "builtin.memory"); w.Code != 403 {
		t.Fatalf("sandbox origin accepted: %d", w.Code)
	}
	if w := req("127.0.0.1:51111", "127.0.0.1:8090", "", "../../admin"); w.Code != 400 {
		t.Fatalf("invalid app ID accepted: %d", w.Code)
	}
	if w := req("127.0.0.1:51111", "127.0.0.1:8090", "", "builtin.memory"); w.Code != 200 {
		t.Fatalf("trusted host rejected: %d %s", w.Code, w.Body.String())
	}
	if w := req("127.0.0.1:51111", "127.0.0.1:8090", "", "official.mupi-lost-notes"); w.Code != 404 {
		t.Fatalf("uninstalled Lost Notes should be recognized but unavailable: %d", w.Code)
	}
}

func TestParentalGameBudgetRejectsInstalledAppStartAtLimit(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	app, err := manager.Install(examplePluginPayload(t), []string{"storage", "controller"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, GameLimitsEnabled: true,
		GameLimitsMinutes: map[string]int{parentalWeekdayKey(now): 1},
	})
	box, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("loading box settings: %v", err)
	}
	box.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	if err := db.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
		runtime.GameSeconds[parentalDayKey(now)] = 60
	})
	h := a.Handler()
	request := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:31415"
		r.Host = "127.0.0.1:8090"
		h.ServeHTTP(rec, r)
		return rec
	}
	if w := request("/api/plugin-apps/touch/apps"); w.Code != 200 {
		t.Fatalf("game library should remain visible: %d: %s", w.Code, w.Body.String())
	}
	if w := request("/plugin-apps/touch?id=" + app.ID); w.Code != 403 {
		t.Fatalf("quota exhausted, but web game launched: %d %s", w.Code, w.Body.String())
	}
	// An approved learning app is exempt only from the game quota.
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("loading settings: %v", err)
	}
	settings.ParentalControl.GameUnrestrictedApps = []string{app.ID}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if w := request("/plugin-apps/touch?id=" + app.ID); w.Code != 200 {
		t.Fatalf("approved learning app still blocked by game quota: %d %s", w.Code, w.Body.String())
	}
}

func TestParentalGameBudgetExtensionRequiresParentScope(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, GameLimitsEnabled: true})
	if _, err := db.CreateScopedAppPairing("Child", "child-game-token", "control"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateScopedAppPairing("Parent", "parent-game-token", "parent"); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	act := func(token, action string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/parental-control/action", strings.NewReader(`{"action":"`+action+`","minutes":15}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		handler.ServeHTTP(w, r)
		return w
	}
	if w := act("child-game-token", "extend_games_today"); w.Code != 403 {
		t.Fatalf("child altered quota: %d", w.Code)
	}
	if w := act("parent-game-token", "extend_games_today"); w.Code != 200 || !strings.Contains(w.Body.String(), `"game_extension_minutes":15`) {
		t.Fatalf("parent extension failed: %d %s", w.Code, w.Body.String())
	}
	if w := act("parent-game-token", "reset_games_today"); w.Code != 200 || !strings.Contains(w.Body.String(), `"game_extension_minutes":0`) {
		t.Fatalf("parent reset failed: %d %s", w.Code, w.Body.String())
	}
}
