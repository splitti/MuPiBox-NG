package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestAppParentProfileViewsRequireParentAndExplicitID(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &API{Store: db}
	for _, p := range []parentProfileInput{{Action: "upsert", ID: "one", Name: "Child one"}, {Action: "upsert", ID: "two", Name: "missing"}} {
		if _, e = a.changeParentProfile(p); e != nil {
			t.Fatal(e)
		}
	}
	limit := 25
	if _, e = a.changeParentProfile(parentProfileInput{Action: "limit", ID: "two", Weekday: "mon", Minutes: &limit}); e != nil {
		t.Fatal(e)
	}
	control, _ := randomAppToken()
	parent, _ := randomAppToken()
	if _, e = db.CreateScopedAppPairing("control", control, "control"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.CreateScopedAppPairing("parent", parent, "parent"); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	a.registerAppSmartHomeRoutes(mux)
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, route := range []struct{ method, path, body string }{{"GET", "/api/app/parent/profiles", ""}, {"POST", "/api/app/parent/profile", `{"id":"two"}`}} {
		for _, tc := range []struct {
			token  string
			status int
		}{{"", 401}, {control, 403}, {parent, 200}} {
			w := call(route.method, route.path, route.body, tc.token)
			if w.Code != tc.status {
				t.Fatal(route.path, w.Code, w.Body.String())
			}
			if w.Code == 200 && (w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "pin_hash")) {
				t.Fatal(w.Header(), w.Body.String())
			}
		}
	}
	w := call("POST", "/api/app/parent/profile", `{"id":"two"}`, parent)
	var d appProfileDetail
	if json.Unmarshal(w.Body.Bytes(), &d) != nil || d.ID != "two" || d.ListeningLimits["mon"] != 25 || len(d.History) != 7 || d.Active {
		t.Fatal(d, w.Body.String())
	}
	w = call("POST", "/api/app/parent/profile", `{"id":"missing"}`, parent)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	w = call("POST", "/api/app/actions/run", `{"command":"/userlimit set mon 5 id:missing","confirmed":true}`, parent)
	if w.Code < 400 {
		t.Fatal("stale ID redirected to another profile")
	}
	if a.parentalRuntimeSnapshot().Profiles["two"].ListeningLimits["mon"] != 25 {
		t.Fatal("wrong profile modified")
	}
	w = call("POST", "/api/app/actions/run", `{"command":"/userlimit set mon 30 id:two","confirmed":true}`, parent)
	if w.Code != 200 || a.parentalRuntimeSnapshot().Profiles["two"].ListeningLimits["mon"] != 30 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestAppParentPolicyRequiresScopeAndConfirmation(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	control, _ := randomAppToken()
	parent, _ := randomAppToken()
	if _, e := db.CreateScopedAppPairing("control", control, "control"); e != nil {
		t.Fatal(e)
	}
	if _, e := db.CreateScopedAppPairing("parent", parent, "parent"); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	a.registerAppParentProfileRoutes(mux)
	call := func(token string, confirmed bool) int {
		on := true
		cfg, _, _ := db.LoadBoxSettings()
		body, _ := json.Marshal(store.ParentAppPolicyChange{Revision: store.ParentAppPolicyRevision(cfg.ParentalControl), Action: "game_enabled", Enabled: &on, Confirmed: confirmed})
		r := httptest.NewRequest("POST", "/api/app/parent/policy", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if call("", true) != 401 || call(control, true) != 403 || call(parent, false) != 400 {
		t.Fatal("scope or confirmation bypass")
	}
	if a.parentalSettings().GameLimitsEnabled {
		t.Fatal("unauthorized policy mutation")
	}
	if call(parent, true) != 200 || !a.parentalSettings().GameLimitsEnabled {
		t.Fatal("authorized update failed")
	}
}
