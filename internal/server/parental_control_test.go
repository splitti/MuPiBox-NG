package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func parentalTestSettings(t *testing.T, parental store.ParentalControlSettings) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:        "de",
		AdminLanguage:   "de",
		Audio:           store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:         store.DisplaySettings{Brightness: 80},
		Theme:           "modern-dark",
		ParentalControl: parental,
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestParentalScheduleDayAndOvernight(t *testing.T) {
	base := store.ParentalControlSettings{
		Enabled: true, ScheduleEnabled: true, AllowedStart: "06:00", AllowedEnd: "21:00",
	}
	loc := time.FixedZone("test", 3600)
	at := func(hour, minute int) time.Time { return time.Date(2026, 10, 3, hour, minute, 0, 0, loc) }

	if status := parentalScheduleStatus(base, at(20, 59)); status.Locked {
		t.Fatalf("20:59 unexpectedly locked: %#v", status)
	}
	if status := parentalScheduleStatus(base, at(21, 0)); !status.Locked || status.Reason != "outside_allowed_hours" {
		t.Fatalf("21:00 should be locked: %#v", status)
	}
	if status := parentalScheduleStatus(base, at(5, 59)); !status.Locked {
		t.Fatalf("05:59 should be locked: %#v", status)
	}

	base.AllowedStart, base.AllowedEnd = "20:00", "06:00"
	if status := parentalScheduleStatus(base, at(23, 30)); status.Locked {
		t.Fatalf("overnight 23:30 unexpectedly locked: %#v", status)
	}
	if status := parentalScheduleStatus(base, at(5, 30)); status.Locked {
		t.Fatalf("overnight 05:30 unexpectedly locked: %#v", status)
	}
	if status := parentalScheduleStatus(base, at(12, 0)); !status.Locked {
		t.Fatalf("overnight 12:00 should be locked: %#v", status)
	}
}

func TestParentalHomeFiltersBlockedProviders(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:          true,
		AllowedStart:     "06:00",
		AllowedEnd:       "21:00",
		BlockedProviders: []string{"spotify"},
	})
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{
			{ID: "spotify", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"},
			{ID: "resume", Labels: map[string]string{"de": "Fortsetzen"}, Provider: "resume-list", SourceType: "limit", SourceRef: "10"},
			{ID: "local", Labels: map[string]string{"de": "Lokal"}, Provider: "local-library"},
		},
	}}}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	home := api.Home()
	if len(home.Categories) != 1 {
		t.Fatalf("categories=%d", len(home.Categories))
	}
	for _, row := range home.Categories[0].Rows {
		if row.ID == "spotify" {
			t.Fatalf("blocked Spotify row leaked into Home: %#v", home)
		}
	}
}

func TestParentalMiddlewareBlocksOutputAndOfflineChanges(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:                  true,
		AllowedStart:             "06:00",
		AllowedEnd:               "21:00",
		BlockOutputSelection:     true,
		BlockChildOfflineChanges: true,
	})
	api := &API{Store: db}

	for _, path := range []string{"/api/output-targets/select", "/api/podcast/offline/download", "/api/ard-sounds/offline/delete"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		if api.parentalRequestAllowed(rec, req) {
			t.Fatalf("%s unexpectedly allowed", path)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s status=%d", path, rec.Code)
		}
	}
}

func TestParentalBlockedProviderRejectsPlaybackTarget(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:          true,
		AllowedStart:     "06:00",
		AllowedEnd:       "21:00",
		BlockedProviders: []string{"spotify"},
	})
	api := &API{Store: db}
	if err := api.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "spotify-album", ID: "abc"}); err == nil || !strings.Contains(err.Error(), "provider spotify is blocked") {
		t.Fatalf("blocked Spotify target error=%v", err)
	}
}

func TestParentalLockedWindowRejectsPlayback(t *testing.T) {
	now := time.Now()
	start := now.Add(time.Hour)
	end := now.Add(2 * time.Hour)
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:         true,
		ScheduleEnabled: true,
		AllowedStart:    start.Format("15:04"),
		AllowedEnd:      end.Format("15:04"),
	})
	api := &API{Store: db}
	if err := api.ExecutePlaybackTarget(t.Context(), PlaybackTarget{Type: "local-folder", ID: "folder"}); err == nil || !strings.Contains(err.Error(), "playback is currently unavailable") {
		t.Fatalf("locked playback error=%v", err)
	}
}

func TestParentalControlRequiresAdminPasswordToEnable(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	api := &API{Store: db}

	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings ok=%v err=%v", ok, err)
	}
	settings.ParentalControl = store.ParentalControlSettings{
		Enabled: true, AllowedStart: "06:00", AllowedEnd: "21:00",
	}
	body, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Admin password") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestParentalQuietWindowAcrossMidnightUsesStartWeekday(t *testing.T) {
	settings := store.ParentalControlSettings{
		Enabled: true,
		QuietWindows: []store.ParentalQuietWindow{{
			Name: "School night", Enabled: true, Weekdays: []string{"fri"}, Start: "21:00", End: "07:00",
		}},
	}
	loc := time.FixedZone("test", 2*60*60)
	friday := time.Date(2026, 10, 2, 22, 0, 0, 0, loc)
	saturday := time.Date(2026, 10, 3, 6, 30, 0, 0, loc)
	saturdayDay := time.Date(2026, 10, 3, 8, 0, 0, 0, loc)
	for _, when := range []time.Time{friday, saturday} {
		reason, name := parentalBaseLockReason(settings, store.ParentalRuntimeState{}, when)
		if reason != "quiet_window" || name != "School night" {
			t.Fatalf("%s reason=%q name=%q", when, reason, name)
		}
	}
	if reason, _ := parentalBaseLockReason(settings, store.ParentalRuntimeState{}, saturdayDay); reason != "" {
		t.Fatalf("08:00 unexpectedly locked: %q", reason)
	}
}

func TestParentalDailyLimitExtensionOverrideAndQuietPrecedence(t *testing.T) {
	now := time.Date(2026, 10, 5, 18, 0, 0, 0, time.FixedZone("test", 2*60*60)) // Monday
	settings := store.ParentalControlSettings{
		Enabled: true, DailyLimitsEnabled: true,
		DailyLimitsMinutes: map[string]int{"mon": 60},
	}
	runtime := store.ParentalRuntimeState{
		DailyExtensionMinutes: map[string]int{},
		ListeningSeconds:      map[string]int64{parentalDayKey(now): 60 * 60},
	}
	if reason, _ := parentalBaseLockReason(settings, runtime, now); reason != "daily_limit" {
		t.Fatalf("limit reason=%q", reason)
	}
	runtime.DailyExtensionMinutes[parentalDayKey(now)] = 15
	if reason, _ := parentalBaseLockReason(settings, runtime, now); reason != "" {
		t.Fatalf("extension should unlock, reason=%q", reason)
	}
	runtime.ListeningSeconds[parentalDayKey(now)] = 75 * 60
	runtime.AllowUntil = now.Add(30 * time.Minute).Format(time.RFC3339)
	if reason, _ := parentalBaseLockReason(settings, runtime, now); reason != "" {
		t.Fatalf("parent override should unlock, reason=%q", reason)
	}
	runtime.QuietNow = true
	if reason, _ := parentalBaseLockReason(settings, runtime, now); reason != "quiet_now" {
		t.Fatalf("quiet now must override allow override, reason=%q", reason)
	}
}

func TestParentalParentEndpointRequiresParentScope(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, AllowedStart: "06:00", AllowedEnd: "21:00"})
	if _, err := db.CreateScopedAppPairing("Player", "control-token", "control"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateScopedAppPairing("Parent", "parent-token", "parent"); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()

	call := func(token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/parental-control/parent", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("control-token"); w.Code != http.StatusForbidden {
		t.Fatalf("control token parent status=%d body=%s", w.Code, w.Body.String())
	}
	if w := call("parent-token"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"history\"") {
		t.Fatalf("parent token status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestParentalParentActionsUpdateRuntime(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, DailyLimitsEnabled: true, DailyLimitsMinutes: map[string]int{"sun": 60, "mon": 60, "tue": 60, "wed": 60, "thu": 60, "fri": 60, "sat": 60},
		AllowedStart: "06:00", AllowedEnd: "21:00",
	})
	if _, err := db.CreateScopedAppPairing("Parent", "parent-token", "parent"); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/parental-control/action", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer parent-token")
		h.ServeHTTP(w, r)
		return w
	}
	if w := post(`{"action":"extend_today","minutes":15}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"daily_extension_minutes\":15") {
		t.Fatalf("extend status=%d body=%s", w.Code, w.Body.String())
	}
	if w := post(`{"action":"quiet_now","minutes":30}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"quiet_now\":true") {
		t.Fatalf("quiet status=%d body=%s", w.Code, w.Body.String())
	}
	if w := post(`{"action":"resume_now"}`); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "\"quiet_now\":true") {
		t.Fatalf("resume status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestParentalResumeEndpointEnforcesBlockedProvider(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:          true,
		AllowedStart:     "00:00",
		AllowedEnd:       "23:59",
		BlockedProviders: []string{"audible"},
	})
	api := &API{Store: db}
	mux := http.NewServeMux()
	api.registerResumeRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/resume", strings.NewReader(`{"provider":"audible","media_id":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocked resume status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSleepAutoReleasePolicy(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil { t.Fatal(err) }
	ends := time.Date(2026, 11, 27, 20, 30, 0, 0, loc)
	days := map[string]string{"mon":"06:30","tue":"06:30","wed":"06:30","thu":"06:30","fri":"06:30","sat":"07:30","sun":"07:30"}
	release := parentalSleepReleaseAt(store.SleepReleaseSettings{Mode:"weekday", Weekdays:days}, ends)
	want := time.Date(2026, 11, 28, 7, 30, 0, 0, loc)
	if !release.Equal(want) { t.Fatalf("release=%v want %v",release,want) }
	s := store.ParentalControlSettings{Enabled:true}
	r := store.ParentalRuntimeState{SleepTimerEndsAt:ends.Format(time.RFC3339),SleepReleaseAt:release.Format(time.RFC3339)}
	for _, tc := range []struct{at time.Time; locked bool}{{ends.Add(-time.Second),false},{ends,true},{release.Add(-time.Second),true},{release,false}} {
		if reason,_ := parentalBaseLockReason(s,r,tc.at); (reason!="")!=tc.locked {t.Fatalf("at %v reason=%s",tc.at,reason)}
	}
	r.QuietNow=true
	if reason,_ := parentalBaseLockReason(s,r,release); reason!="quiet_now" {t.Fatalf("manual lock cleared: %s",reason)}
	r.QuietNow=false
	s.ScheduleEnabled=true
	s.AllowedStart="08:00"
	s.AllowedEnd="20:00"
	if reason,_ := parentalBaseLockReason(s,r,release); reason!="outside_allowed_hours" {t.Fatalf("schedule bypass: %s",reason)}
	r.SleepReleaseAt=""
	if !parentalSleepLocked(r,release) {t.Fatal("legacy lock released")}
	if got:=parentalSleepReleaseAt(store.SleepReleaseSettings{Mode:"duration",Hours:8},ends); !got.Equal(ends.Add(8*time.Hour)) {t.Fatal(got)}
	if got:=parentalSleepReleaseAt(store.SleepReleaseSettings{Mode:"clock",Clock:"07:00"},ends); got.Hour()!=7 || got.Day()!=28 {t.Fatal(got)}
}

func TestSleepReleaseDST(t *testing.T) {
	loc,err:=time.LoadLocation("Europe/Berlin")
	if err!=nil {t.Fatal(err)}
	policy:=store.SleepReleaseSettings{Mode:"clock",Clock:"02:30"}
	spring:=parentalSleepReleaseAt(policy,time.Date(2026,3,28,23,0,0,0,loc))
	if spring.Format(time.RFC3339)!="2026-03-29T03:00:00+02:00" {t.Fatal(spring)}
	autumn:=parentalSleepReleaseAt(policy,time.Date(2026,10,24,23,0,0,0,loc))
	if autumn.Format(time.RFC3339)!="2026-10-25T02:30:00+01:00" {t.Fatal(autumn)}
}

func TestSleepReleasePersistAndNormalize(t *testing.T) {
	db:=parentalTestSettings(t,store.ParentalControlSettings{Enabled:true})
	ends:=time.Now().Add(-2*time.Hour)
	release:=ends.Add(time.Hour)
	if err:=db.SaveParentalRuntime(store.ParentalRuntimeState{SleepTimerEndsAt:ends.Format(time.RFC3339),SleepReleaseAt:release.Format(time.RFC3339),QuietNow:true});err!=nil {t.Fatal(err)}
	api:=&API{Store:db}
	if !api.normalizeParentalRuntimeNow(time.Now()) {t.Fatal("expired timer not cleaned")}
	r:=api.parentalRuntimeSnapshot()
	if r.SleepTimerEndsAt!="" || r.SleepReleaseAt!="" || !r.QuietNow {t.Fatalf("unexpected runtime: %#v",r)}
	restarted:=(&API{Store:db}).parentalRuntimeSnapshot()
	if restarted.SleepReleaseAt!="" || !restarted.QuietNow {t.Fatalf("unexpected persisted runtime: %#v",restarted)}
}

func TestSleepReleaseParentAction(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled: true, SleepRelease: store.SleepReleaseSettings{Mode: "duration", Hours: 8},
	})
	for _, pair := range []struct{ name, token, scope string }{{"Parent","parent-token","parent"},{"Player","control-token","control"}} {
		if _, err := db.CreateScopedAppPairing(pair.name,pair.token,pair.scope); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Store:db}
	h := api.Handler()
	post := func(token, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost,"/api/parental-control/action",strings.NewReader(body))
		r.Header.Set("Content-Type","application/json")
		r.Header.Set("Authorization","Bearer "+token)
		h.ServeHTTP(w,r)
		return w
	}
	body := `{"action":"sleep_timer","minutes":30}`
	if w:=post("control-token",body); w.Code!=http.StatusForbidden { t.Fatalf("control token status=%d",w.Code) }
	if w:=post("parent-token",body); w.Code!=http.StatusOK {t.Fatalf("start status=%d body=%s",w.Code,w.Body)}
	r:=api.parentalRuntimeSnapshot()
	ends,_:=time.Parse(time.RFC3339,r.SleepTimerEndsAt)
	release,_:=time.Parse(time.RFC3339,r.SleepReleaseAt)
	if release.Sub(ends)!=8*time.Hour {t.Fatalf("default release=%v, ends=%v",release,ends)}
	if w:=post("parent-token",`{"action":"sleep_timer","minutes":30,"sleep_release":{"mode":"duration","hours":-1}}`);w.Code!=http.StatusBadRequest {t.Fatalf("invalid status=%d",w.Code)}
	if got:=api.parentalRuntimeSnapshot();got.SleepReleaseAt!=r.SleepReleaseAt {t.Fatal("invalid request modified timer")}
	if w:=post("parent-token",`{"action":"cancel_sleep_timer"}`);w.Code!=http.StatusOK {t.Fatalf("cancel status=%d",w.Code)}
	if got:=api.parentalRuntimeSnapshot();got.SleepTimerEndsAt!=""||got.SleepReleaseAt!="" {t.Fatal("cancel left deadline")}
}

func TestThemeQuietWindowIndependentOfPlaybackLock(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	settings := store.ParentalControlSettings{Enabled: true, QuietWindows: []store.ParentalQuietWindow{{
		Name: "Mittag", Enabled: true, Weekdays: []string{"mon"}, Start: "12:00", End: "13:00",
	}}}
	runtime := store.ParentalRuntimeState{AllowUntil: now.Add(time.Hour).Format(time.RFC3339)}
	status := parentalPolicyStatus(settings, runtime, now)
	if !status.InQuietWindow || status.Locked {
		t.Fatalf("overridden quiet window: %+v", status)
	}
	if parentalPolicyStatus(settings, runtime, now.Add(time.Hour)).InQuietWindow {
		t.Fatal("window still active at end")
	}
	settings.Enabled = false
	if parentalPolicyStatus(settings, runtime, now).InQuietWindow {
		t.Fatal("disabled policy reported quiet time")
	}
}
