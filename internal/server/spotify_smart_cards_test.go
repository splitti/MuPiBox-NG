package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestSubscriptionChangesLeaveTheOthersAlone(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{PinnedAlbums: "a1 a2", ExplicitIDs: "p1", ArtistSubscriptions: "x1 all 1-5 -\nx2 single"}
	for _, id := range []string{"album:a3", "artist:x3", "playlist:p2"} {
		if e := addSubscription(&cfg, id); e != nil {
			t.Fatal(id, e)
		}
		if e := removeSubscription(&cfg, id); e != nil {
			t.Fatal(id, e)
		}
	}
	if got := strings.Join(subscriptionIDs(cfg), " "); got != "prefix playlist:p1 artist:x1 artist:x2 album:a1 album:a2" {
		t.Fatal(got)
	}
	if e := removeSubscription(&cfg, "artist:x2"); e != nil || cfg.ArtistSubscriptions != "x1 all 1-5 -" {
		t.Fatal(cfg.ArtistSubscriptions, e)
	}
	for _, bad := range []string{"album:a1", "album:b c", "show:x", "album:"} {
		if addSubscription(&cfg, bad) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if removeSubscription(&cfg, "prefix") == nil {
		t.Fatal("removed the prefix rule")
	}
}

func TestSubscriptionNewsStartAfterTheFirstRun(t *testing.T) {
	sources := syncSources{Items: map[string][]string{"artist:x": {"album:1"}}, Name: map[string]string{"artist:x": "X"}, Cover: map[string]string{}}
	plan := rememberSubscriptions(map[string]store.SpotifySubscription{}, sources, "t1")
	if len(plan["artist:x"].New) != 0 || plan["artist:x"].Name != "X" {
		t.Fatal(plan)
	}
	sources.Items["artist:x"] = []string{"album:1", "album:2"}
	plan = rememberSubscriptions(plan, sources, "t2")
	if len(plan["artist:x"].New) != 1 || plan["artist:x"].New["album:2"] != "t2" {
		t.Fatal(plan)
	}
}

func TestSubscriptionPauseTargetAndHidden(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{Prefix: "MuPiBox", ImportAlbums: true, RowID: "music", PinnedAlbums: "keep skip"}
	plan := map[string]store.SpotifySubscription{
		"album:skip": {Paused: true},
		"album:keep": {RowID: "other"},
		"prefix":     {Hidden: []string{"album:album1"}},
	}
	items, _, sources, e := collectSmartSyncSources(context.Background(), fakeSyncCatalog{}, cfg, plan)
	if e != nil || len(items) != 1 || items[0].ProviderID != "keep" || items[0].RowID != "other" {
		t.Fatal(items, e)
	}
	if _, asked := sources.Items["album:skip"]; asked {
		t.Fatal("paused source queried")
	}
	before := syncSettingsRevision(cfg, plan)
	if syncSettingsRevision(cfg, rememberSubscriptions(plan, sources, "t")) != before {
		t.Fatal("a run alone must not look like a settings change")
	}
}

func TestSubscriptionAPI(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); e != nil {
		t.Fatal(e)
	}
	handler := (&API{Store: db}).Handler()
	var cookie *http.Cookie
	call := func(method, url, body, match string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if match != "" {
			req.Header.Set("If-Match", match)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		return reply
	}
	const subs = "/api/admin/spotify/smart-sync/subscriptions"
	if code := call("PUT", "/api/admin/password", `{"new_password":"PersistentAdmin123"}`, "").Code; code != 200 {
		t.Fatal(code)
	}
	if code := call("GET", subs, "", "").Code; code != 401 {
		t.Fatal("without a session:", code)
	}
	for _, c := range call("POST", "/api/admin/login", `{"password":"PersistentAdmin123"}`, "").Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	// A fresh box has no destination: adding takes the one chosen in the form.
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []store.Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = db.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	if r := call("POST", subs, `{"id":"album:first","action":"add","row_id":"sync"}`, ""); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	cfg := `{"enabled":false,"prefix":"MuPiBox","row_id":"sync","interval_minutes":60,"import_albums":true,"prune_managed":false}`
	if r := call("PUT", "/api/admin/spotify/smart-sync", cfg, ""); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	stale, e := db.LoadSpotifySmartSync()
	if e != nil {
		t.Fatal(e)
	}
	before := syncConfigRevision(stale)
	for _, body := range []string{`{"id":"artist:abc","action":"add","name":"A","cover":"http://insecure"}`, `{"id":"album:def","action":"add"}`, `{"id":"artist:abc","action":"update","paused":true}`} {
		if r := call("POST", subs, body, ""); r.Code != 200 {
			t.Fatal(body, r.Code, r.Body.String())
		}
	}
	got := call("GET", subs, "", "").Body.String()
	if !strings.Contains(got, `"id":"artist:abc"`) || !strings.Contains(got, `"paused":true`) || strings.Contains(got, "insecure") {
		t.Fatal(got)
	}
	// The expert form loaded before the cards changed must not undo them.
	if code := call("PUT", "/api/admin/spotify/smart-sync", cfg, before).Code; code != 409 {
		t.Fatal("stale form accepted:", code)
	}
	if r := call("POST", subs, `{"id":"artist:abc","action":"remove"}`, ""); r.Code != 200 || strings.Contains(r.Body.String(), "artist:abc") || !strings.Contains(r.Body.String(), "album:def") {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, body := range []string{`{"id":"artist:nope","action":"update","paused":true}`, `{"id":"album:def","action":"update","row_id":"missing"}`, `{"id":"prefix","action":"remove"}`} {
		if code := call("POST", subs, body, "").Code; code != 400 {
			t.Fatal(body, code)
		}
	}
}
