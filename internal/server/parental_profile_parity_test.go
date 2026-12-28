package server

import (
	"context"
	"encoding/json"
	"mupibox/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParentalNamedProfileCommands(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, e := a.changeParentProfile(in); e != nil {
			t.Fatal(e)
		}
	}
	change(parentProfileInput{Action: "upsert", ID: "one", Name: "Kind 1"})
	change(parentProfileInput{Action: "upsert", ID: "two", Name: "Kind 2"})
	change(parentProfileInput{Action: "select", ID: "one"})
	now := time.Now()
	day := parentalDayKey(now)
	c := telegramSettings{Parental: true}
	pending := map[int64]telegramPendingCommand{}
	run := func(command string) string {
		t.Helper()
		code, reply := a.runSmartCommand(context.Background(), command, c.allows, true)
		if code != 200 {
			t.Fatal(command, code, reply)
		}
		return reply
	}
	if s := run("/extend 20 Kind 2"); !strings.Contains(s, "Kind 2") {
		t.Fatal(s)
	}
	run("/gameextend 15 two")
	run("/limit set mon 45 Kind 2")
	if s := run("/userstatus Kind 2"); !strings.Contains(s, "Kind 2") {
		t.Fatal(s)
	}
	r := a.parentalRuntimeSnapshot()
	if r.ActiveProfile != "one" || r.Profiles["two"].ListeningExtensions[day] != 20 || r.Profiles["two"].GameExtensions[day] != 15 || r.Profiles["two"].ListeningLimits["mon"] != 45 || r.Profiles["one"].ListeningExtensions[day] != 0 {
		t.Fatal(r)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		p := r.Profiles["one"]
		p.GameSeconds[day] = 120
		r.Profiles["one"] = p
		p = r.Profiles["two"]
		p.GameSeconds[day] = 240
		r.Profiles["two"] = p
	})
	reply := a.telegramConfirmedCommand(context.Background(), c, 1, "/resetgames", true, pending, now)
	if !strings.Contains(reply, "/resetgames one") {
		t.Fatal(reply)
	}
	change(parentProfileInput{Action: "select", ID: "two"})
	reply = a.telegramConfirmedCommand(context.Background(), c, 1, "/confirm", true, pending, now.Add(time.Second))
	r = a.parentalRuntimeSnapshot()
	if r.ActiveProfile != "two" || r.Profiles["one"].GameSeconds[day] != 0 || r.Profiles["two"].GameSeconds[day] != 240 {
		t.Fatal(reply, r)
	}
	code, _ := a.runSmartCommand(context.Background(), "/status Kind 2", telegramSettings{}.allows, true)
	if code != 403 {
		t.Fatal("unprivileged profile status", code)
	}
	code, _ = a.runSmartCommand(context.Background(), "/extend 20 missing", c.allows, true)
	if code != 400 {
		t.Fatal(code)
	}
}
func TestParentalProfileFavoritesIsolation(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, e := a.changeParentProfile(in); e != nil {
			t.Fatal(e)
		}
	}
	change(parentProfileInput{Action: "upsert", ID: "one", Name: "Kind 1"})
	change(parentProfileInput{Action: "upsert", ID: "two", Name: "Kind 2"})
	h := a.Handler()
	item := func(id string) HomeItem {
		return HomeItem{ID: id, Title: id, Provider: "spotify", PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", ID: id}}
	}
	toggle := func(scope, id string, want int) {
		raw, _ := json.Marshal(map[string]any{"item": item(id), "scope": scope})
		req := httptest.NewRequest("POST", "/api/favorites/toggle", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	toggle("", "original", 200)
	change(parentProfileInput{Action: "select", ID: "one"})
	toggle(favoriteScope("one"), "first", 200)
	change(parentProfileInput{Action: "select", ID: "two"})
	toggle(favoriteScope("one"), "wrong-profile", 409)
	toggle("", "no-scope", 409)
	toggle(favoriteScope("two"), "second", 200)
	fresh := &API{Store: db}
	items, _, e := fresh.favoriteItems()
	if e != nil || len(items) != 1 || items[0].Title != "second" {
		t.Fatal(items, e)
	}
	change(parentProfileInput{Action: "select", ID: "one"})
	items, _, e = a.favoriteItems()
	if e != nil || len(items) != 1 || items[0].Title != "first" {
		t.Fatal(items, e)
	}
	change(parentProfileInput{Action: "select", ID: ""})
	items, _, e = a.favoriteItems()
	if e != nil || len(items) != 1 || items[0].Title != "original" {
		t.Fatal(items, e)
	}
	change(parentProfileInput{Action: "delete", ID: "one"})
	if _, e = a.changeParentProfile(parentProfileInput{Action: "upsert", ID: "one", Name: "New child"}); e == nil {
		t.Fatal("the ID of a child in the bin was given to another one")
	}
	if _, e = a.changeChild(childInput{Action: "purge", ID: "one"}); e != nil {
		t.Fatal(e)
	}
	change(parentProfileInput{Action: "upsert", ID: "one", Name: "New child"})
	change(parentProfileInput{Action: "select", ID: "one"})
	items, _, e = a.favoriteItems()
	if e != nil || len(items) != 0 {
		t.Fatal("recreated profile retained old bookmarks", items, e)
	}
}
func TestParentalSharedPhotoListeningUnion(t *testing.T) {
	now := time.Now()
	day := parentalDayKey(now)
	weekday := parentalWeekdayKey(now)
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, DailyLimitsEnabled: true, DailyLimitsMinutes: map[string]int{weekday: 1}})
	a := &API{Store: db}
	off, on := false, true
	if e := a.changePhotoBudget(photoChange{Action: "mode", ID: "box", Independent: &off, Shared: &on}, now); e != nil {
		t.Fatal(e)
	}
	a.recordPhotoActivity(true, now)
	a.recordCombinedListening(now.Add(time.Second), 1, false)
	a.recordPhotoActivity(true, now.Add(2*time.Second))
	a.recordCombinedListening(now.Add(2*time.Second), 1, true)
	r := a.parentalRuntimeSnapshot()
	if r.ListeningSeconds[day] != 2 || r.Photos.Seconds[day] != 2 {
		t.Fatal("shared time double-counted or lost", r)
	}
	a.recordCombinedListening(now.Add(10*time.Second), 2, false)
	if got := a.parentalRuntimeSnapshot().ListeningSeconds[day]; got != 2 {
		t.Fatal("stale heartbeat counted", got)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] = 60 })
	if s := a.photoStatusAt(now); s.Allowed || s.Reason != "daily_limit" {
		t.Fatal(s)
	}
}

func TestParentalProfileLibrarySelection(t *testing.T) {
	a, db := homeCacheTestAPI(t)
	nav, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	nav.Categories[0].Rows = append(nav.Categories[0].Rows, store.Row{ID: "second-radio", Provider: "radio", Labels: map[string]string{"de": "Second"}})
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err = db.InsertRadioStation("second-radio", store.RadioStation{Name: "other", DisplayName: "Other station", StreamURL: "http://stream.example/other"}); err != nil {
		t.Fatal(err)
	}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, err = a.changeParentProfile(in); err != nil {
			t.Fatal(err)
		}
	}
	change(parentProfileInput{Action: "upsert", ID: "one", Name: "Kind 1"})
	change(parentProfileInput{Action: "upsert", ID: "two", Name: "Kind 2"})
	restricted := true
	change(parentProfileInput{Action: "library", ID: "two", LibraryRestricted: &restricted, LibraryRows: []string{"second-radio"}})
	change(parentProfileInput{Action: "select", ID: "one"})
	body, _, err := a.homeResponse(time.Now())
	if err != nil || !strings.Contains(string(body), "WDR 2") || !strings.Contains(string(body), "Other station") {
		t.Fatal(string(body), err)
	}
	change(parentProfileInput{Action: "select", ID: "two"})
	body, _, err = a.homeResponse(time.Now())
	if err != nil || strings.Contains(string(body), "WDR 2") || !strings.Contains(string(body), "Other station") {
		t.Fatal(string(body), err)
	}
	if _, err = a.changeParentProfile(parentProfileInput{Action: "library", ID: "two", LibraryRestricted: &restricted, LibraryRows: []string{"missing"}}); err == nil {
		t.Fatal("invalid row saved")
	}
	change(parentProfileInput{Action: "library", ID: "two", LibraryRestricted: &restricted})
	if got := a.Home(); len(got.Categories) != 0 {
		t.Fatal("empty library fell back to global", got)
	}
	fresh := &API{Store: db}
	if got := fresh.profileHomeConfig(); len(got.Categories) != 0 {
		t.Fatal("library not persisted", got)
	}
	change(parentProfileInput{Action: "select", ID: ""})
	if got := a.Home(); len(got.Categories) != 1 || len(got.Categories[0].Rows) != 2 {
		t.Fatal("shared library altered", got)
	}
}

func TestProfileSpotifySubscriptionsIndependent(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []store.Row{{ID: "spotify-row", Provider: "spotify", Labels: map[string]string{"de": "Spotify"}}}}}}
	if e := db.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"a", "b"} {
		if _, e := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "album", ProviderID: id, ProviderName: "Album " + id}); e != nil {
			t.Fatal(e)
		}
	}
	change := func(in parentProfileInput) {
		t.Helper()
		if _, e := a.changeParentProfile(in); e != nil {
			t.Fatal(e)
		}
	}
	restricted := true
	for _, id := range []string{"one", "two"} {
		change(parentProfileInput{Action: "upsert", ID: id, Name: id})
	}
	change(parentProfileInput{Action: "spotify_library", ID: "one", SpotifyRestricted: &restricted, SpotifyItems: []string{"spotify-album-a"}})
	change(parentProfileInput{Action: "spotify_library", ID: "two", SpotifyRestricted: &restricted, SpotifyItems: []string{"spotify-album-b"}})
	for _, tc := range []struct{ id, want, not string }{{"one", "spotify-album-a", "spotify-album-b"}, {"two", "spotify-album-b", "spotify-album-a"}} {
		change(parentProfileInput{Action: "select", ID: tc.id})
		body, _, e := a.homeResponse(time.Now())
		if e != nil || !strings.Contains(string(body), tc.want) || strings.Contains(string(body), tc.not) {
			t.Fatal(tc, string(body), e)
		}
	}
	change(parentProfileInput{Action: "spotify_library", ID: "two", SpotifyRestricted: &restricted})
	body, _, e := a.homeResponse(time.Now())
	if e != nil || strings.Contains(string(body), "spotify-album-") {
		t.Fatal(string(body), e)
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "spotify_library", ID: "two", SpotifyRestricted: &restricted, SpotifyItems: []string{"fake"}}); e == nil {
		t.Fatal("invalid subscription accepted")
	}
	fresh := &API{Store: db}
	body, _, e = fresh.homeResponse(time.Now())
	if e != nil || strings.Contains(string(body), "spotify-album-") {
		t.Fatal("profile filter not persistent", string(body), e)
	}
	change(parentProfileInput{Action: "select", ID: ""})
	body, _, e = a.homeResponse(time.Now())
	if e != nil || !strings.Contains(string(body), "spotify-album-a") || !strings.Contains(string(body), "spotify-album-b") {
		t.Fatal("shared library altered", string(body), e)
	}
}
