package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

// Runs unchanged on ARM64/Pi 4 with a file-backed SQLite DB in t.TempDir.
// No production configuration, player, audio, or services are touched.
func TestParentalGameBudgetReopenSQLite(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "game-budget-qa.sqlite")
	db, err := store.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	box := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		ParentalControl: store.ParentalControlSettings{
			Enabled: true, GameLimitsEnabled: true,
			GameLimitsMinutes: map[string]int{"sun": 30},
		},
	})
	if err := db.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	begin := time.Date(2026, 11, 22, 19, 0, 0, 0, time.Local)
	api.recordGameActivity("builtin.memory", begin)
	api.recordGameActivity("builtin.memory", begin.Add(2*time.Second))
	api.recordGameActivity("", begin.Add(3*time.Second))
	api.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
		runtime.GameExtensionMinutes["2026-11-22"] = 15
	})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	saved, err := reopened.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if saved.GameSeconds["2026-11-22"] != 3 || saved.GameExtensionMinutes["2026-11-22"] != 15 {
		t.Fatalf("not persisted across SQLite reopen: %+v", saved)
	}
	if _, found, err := reopened.LoadBoxSettings(); err != nil || !found {
		t.Fatalf("box settings lost after reopen: found=%t err=%v", found, err)
	}
}

func TestParentalGameBudgetBerlinDSTTransition(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("timezone database unavailable: %v", err)
	}
	for _, tc := range []struct {
		name string
		from time.Time
		date string
	}{
		{"summer_forward", time.Date(2026, 3, 29, 1, 59, 58, 0, time.FixedZone("CET", 3600)).In(berlin), "2026-03-29"},
		{"winter_backward", time.Date(2026, 10, 25, 2, 59, 58, 0, time.FixedZone("CEST", 7200)).In(berlin), "2026-10-25"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := parentalTestSettings(t, store.ParentalControlSettings{
				Enabled: true, GameLimitsEnabled: true, GameLimitsMinutes: map[string]int{"sun": 30},
			})
			api := &API{Store: db}
			api.recordGameActivity("builtin.memory", tc.from)
			api.recordGameActivity("builtin.memory", tc.from.Add(2*time.Second))
			api.recordGameActivity("", tc.from.Add(4*time.Second))
			usage, err := db.LoadParentalRuntime()
			if err != nil {
				t.Fatal(err)
			}
			if got := usage.GameSeconds[tc.date]; got != 4 {
				t.Fatalf("DST charged %d seconds, wanted 4 on %s", got, tc.date)
			}
		})
	}
}

func TestParentalGameBudgetNativeQtSessionAtLimit(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	for name, content := range map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.native-limit-qa","name":"Native QA","version":"0.1.0","runtime":"qtquick-scene","entry":"scene.json","permissions":[]}`,
		"scene.json":    `{"sceneVersion":1,"background":"#102539","elements":[{"type":"button","x":30,"y":30,"width":120,"height":50,"text":"OK","action":"increment"}]}`,
	} {
		file, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	app, err := pluginAppManager().Install(payload.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pluginTouchTokens.revokeApp(app.ID)
	now := time.Now()
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, GameLimitsEnabled: true, GameLimitsMinutes: map[string]int{parentalWeekdayKey(now): 1},
	})
	box, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings unavailable: %v", err)
	}
	box.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	if err := db.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	api.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
		runtime.GameSeconds[parentalDayKey(now)] = 60
	})
	handler := api.Handler()
	start := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/plugin-apps/touch/"+app.ID+"/native-session", strings.NewReader("{}"))
		r.RemoteAddr, r.Host = "127.0.0.1:12123", "127.0.0.1:8090"
		r.Header.Set("Content-Type", "application/json;charset=UTF-8")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if got := start(); got.Code != http.StatusForbidden {
		t.Fatalf("native Qt game started despite exhausted quota: %d %s", got.Code, got.Body.String())
	}
	box.ParentalControl.GameUnrestrictedApps = []string{app.ID}
	if err := db.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
	if got := start(); got.Code != http.StatusOK {
		t.Fatalf("exempt Qt learning app did not start: %d %s", got.Code, got.Body.String())
	}
	api.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
		runtime.QuietNow = true
	})
	if got := start(); got.Code != http.StatusForbidden {
		t.Fatalf("Qt app bypassed global quiet-time lock: %d %s", got.Code, got.Body.String())
	}
}

func BenchmarkParentalGameActivityLoopback(b *testing.B) {
	db, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	box := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		ParentalControl: store.ParentalControlSettings{
			Enabled: true, GameLimitsEnabled: true,
			GameLimitsMinutes: map[string]int{parentalWeekdayKey(time.Now()): 1440},
		},
	})
	if err := db.SaveBoxSettings(box); err != nil {
		b.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/parental-control/game-activity", strings.NewReader(`{"app_id":"builtin.memory"}`))
		req.RemoteAddr = "127.0.0.1:23456"
		req.Host = "127.0.0.1:8090"
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 200 {
			b.Fatalf("game pulse failed: %d: %s", w.Code, w.Body.String())
		}
	}
}
