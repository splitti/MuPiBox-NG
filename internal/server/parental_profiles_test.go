package server

import (
	"context"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParentalProfilesIndependentAndPersistent(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &API{Store: db}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, e := a.changeParentProfile(in); e != nil {
			t.Fatal(e)
		}
	}
	change(parentProfileInput{Action: "upsert", ID: "one", Name: "Kind 1"})
	change(parentProfileInput{Action: "upsert", ID: "two", Name: "Kind 2"})
	now := time.Now()
	day := parentalDayKey(now)
	weekday := parentalWeekdayKey(now)
	limit := 10
	change(parentProfileInput{Action: "limit", ID: "one", Weekday: weekday, Minutes: &limit})
	change(parentProfileInput{Action: "limit", ID: "one", Weekday: weekday, Minutes: &limit, Game: true})
	change(parentProfileInput{Action: "select", ID: "one"})
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.ListeningSeconds[day] = 600
		profileAddSeconds(r, day, 600, false)
		r.GameSeconds[day] = 600
		profileAddSeconds(r, day, 600, true)
	})
	settings := store.ParentalControlSettings{Enabled: true}
	r := a.parentalRuntimeSnapshot()
	if reason, _ := parentalBaseLockReason(settings, r, now); reason != "daily_limit" {
		t.Fatal("profile listening not enforced", reason)
	}
	if reason := parentalGameReason(settings, r, "official.game", now); reason != "game_daily_limit" {
		t.Fatal("profile game not enforced", reason)
	}
	// A parent can switch profiles, but the box-wide totals are not reset.
	change(parentProfileInput{Action: "select", ID: "Kind 2"})
	r = a.parentalRuntimeSnapshot()
	if reason, _ := parentalBaseLockReason(settings, r, now); reason != "" {
		t.Fatal("other profile inherited restriction", reason)
	}
	if r.ListeningSeconds[day] != 600 || r.GameSeconds[day] != 600 {
		t.Fatal("global totals reset")
	}
	settings.DailyLimitsEnabled = true
	settings.DailyLimitsMinutes = map[string]int{weekday: 10}
	if reason, _ := parentalBaseLockReason(settings, r, now); reason != "daily_limit" {
		t.Fatal("global listening bypassed", reason)
	}
	change(parentProfileInput{Action: "limit", ID: "two", Weekday: weekday, Minutes: &limit, Game: true})
	r = a.parentalRuntimeSnapshot()
	if reason := parentalGameReason(settings, r, "official.game", now); reason != "daily_limit" {
		t.Fatal("global listening rule bypassed by profile game budget", reason)
	}
	change(parentProfileInput{Action: "select", ID: "one"})
	if e = a.applyParentalAppTimeAction("extend_games_today", 5, now); e != nil {
		t.Fatal(e)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { profileChangeBudget(r, day, 5, false, false) })
	fresh := &API{Store: db}
	r = fresh.parentalRuntimeSnapshot()
	p, ok := r.CurrentProfile()
	if !ok || r.ActiveProfile != "one" || p.ListeningSeconds[day] != 600 || p.GameSeconds[day] != 600 || p.ListeningExtensions[day] != 5 || p.GameExtensions[day] != 5 {
		t.Fatal("profile state lost", r)
	}
	if r.DailyExtensionMinutes[day] != 0 || r.GameExtensionMinutes[day] != 0 {
		t.Fatal("profile extension bypassed global budget")
	}
	if _, e = a.changeParentProfile(parentProfileInput{Action: "delete", ID: "one"}); e == nil {
		t.Fatal("active profile deleted")
	}
	if _, e = a.changeParentProfile(parentProfileInput{Action: "select", ID: "missing"}); e == nil {
		t.Fatal("unknown profile selected")
	}
}
func TestParentalProfileScopes(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &API{Store: db}
	mux := http.NewServeMux()
	a.registerParentProfileRoutes(mux)
	a.registerAppSmartHomeRoutes(mux)
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/parental/profiles", nil))
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	control, _ := randomAppToken()
	parent, _ := randomAppToken()
	if _, e = db.CreateScopedAppPairing("control", control, "control"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.CreateScopedAppPairing("parent", parent, "parent"); e != nil {
		t.Fatal(e)
	}
	call := func(token, command string, confirmed bool) int {
		raw, _ := json.Marshal(map[string]any{"command": command, "confirmed": confirmed})
		req := httptest.NewRequest("POST", "/api/app/actions/run", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if code := call(control, "/users", false); code != 403 {
		t.Fatal(code)
	}
	if code := call(control, "/useradd child Child", true); code != 403 {
		t.Fatal(code)
	}
	if code := call(parent, "/useradd child Child", false); code != 409 {
		t.Fatal(code)
	}
	if code := call(parent, "/useradd child Child", true); code != 200 {
		t.Fatal(code)
	}
	if code := call(parent, "/user child", true); code != 200 {
		t.Fatal(code)
	}
	action, raw := mqttClassicCommand("user/set", "Child")
	status, _ := a.executeSmartHomeAction(context.Background(), action, raw, mqttSettings{Control: true}.allows)
	if status != 403 {
		t.Fatal("classic MQTT unauthorized user switch", status)
	}
	status, _ = a.executeSmartHomeAction(context.Background(), action, raw, mqttSettings{Parental: true}.allows)
	if status != 200 {
		t.Fatal(status)
	}
}

func TestProfileCreateRenameAreNotUpserts(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	change := func(action, id, name string) (parentProfileList, error) {
		return a.changeParentProfile(parentProfileInput{Action: action, ID: id, Name: name})
	}
	if _, err := change("create", "first", "First"); err != nil {
		t.Fatal(err)
	}
	if _, err := change("create", "first", "Wrong"); err == nil {
		t.Fatal("create overwrote existing profile")
	}
	if _, err := change("rename", "missing", "Second"); err == nil {
		t.Fatal("rename created a profile")
	}
	if _, err := change("create", "second", "First"); err == nil {
		t.Fatal("duplicate name accepted")
	}
	limit := 30
	if _, err := a.changeParentProfile(parentProfileInput{Action: "limit", ID: "first", Weekday: "mon", Minutes: &limit}); err != nil {
		t.Fatal(err)
	}
	list, err := change("rename", "first", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Profiles) != 1 || list.Profiles[0].ID != "first" || list.Profiles[0].Name != "Renamed" || list.Profiles[0].ListeningLimits["mon"] != 30 || list.MaxProfiles != store.MaxParentalProfiles {
		t.Fatal("rename lost settings")
	}
	if _, err := change("select", "first", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := change("delete", "first", ""); err == nil {
		t.Fatal("active profile deleted")
	}
}

func TestAudibleProgressChoiceRequiresInactiveProfileAndAdmin(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, err := a.selectProfileRequest(context.Background(), in, nil); err != nil {
			t.Fatal(err)
		}
	}
	change(parentProfileInput{Action: "create", ID: "one", Name: "One"})
	change(parentProfileInput{Action: "create", ID: "two", Name: "Two"})
	change(parentProfileInput{Action: "select", ID: "one"})
	if a.activeProgressPolicy().AudibleCloudSync() {
		t.Fatal("named profile must be isolated by default")
	}
	enabled := true
	if _, err := a.selectProfileRequest(context.Background(), parentProfileInput{Action: "audible_progress", ID: "one", AudibleSharedProgress: &enabled}, nil); err == nil {
		t.Fatal("active profile mode changed")
	}
	req := httptest.NewRequest("POST", "/api/admin/parental/profiles", strings.NewReader(`{"action":"audible_progress","id":"two","audible_shared_progress":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handleProfileChange(w, req, false)
	if w.Code != 403 {
		t.Fatalf("remote profile control changed provider policy: %d", w.Code)
	}
	change(parentProfileInput{Action: "audible_progress", ID: "two", AudibleSharedProgress: &enabled})
	change(parentProfileInput{Action: "select", ID: "two"})
	if !a.activeProgressPolicy().AudibleCloudSync() || a.activeProgressPolicy().Account("audible", "") != "" {
		t.Fatal("explicit account scope not installed")
	}
	fresh := &API{Store: db}
	if !fresh.activeProgressPolicy().AudibleCloudSync() {
		t.Fatal("choice not persisted")
	}
	change(parentProfileInput{Action: "select", ID: "one"})
	enabled = false
	change(parentProfileInput{Action: "audible_progress", ID: "two", AudibleSharedProgress: &enabled})
	change(parentProfileInput{Action: "select", ID: "two"})
	if a.activeProgressPolicy().AudibleCloudSync() {
		t.Fatal("local scope not restored")
	}
}
