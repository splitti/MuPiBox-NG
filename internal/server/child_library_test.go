package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

type childRig struct {
	*testing.T
	db *store.Store
	a  *API
}

// Two children, one album each by hand, one album both get through different
// subscriptions, a radio row, a podcast and the box's own files.
func newChildRig(t *testing.T) childRig {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	r := childRig{t, db, &API{Store: db}}
	label := func(s string) map[string]string { return map[string]string{"de": s} }
	nas, err := store.NASSourceRef("nas1", "Musik")
	r.must(err)
	r.must(db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "music", Labels: label("Musik"), Rows: []store.Row{
		{ID: "files", Provider: "local-library", Labels: label("Dateien")},
		{ID: "nas", Provider: "nas-library", SourceType: "path", SourceRef: nas, Labels: label("NAS")},
		{ID: "spotify", Provider: "spotify", Labels: label("Spotify")},
		{ID: "radio", Provider: "radio", Labels: label("Radio")},
		{ID: "pod", Provider: "podcast", SourceType: "feed", SourceRef: "https://pod.example/feed", OfflineCacheMode: "off", Labels: label("Podcast")},
	}}}}))
	for _, id := range []string{"manual1", "manual2"} {
		_, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify", ProviderType: "album", ProviderID: id, ProviderName: id, DisplayName: id})
		r.must(err)
	}
	r.must(db.SaveSpotifySmartSync(store.SpotifySmartSyncConfig{Prefix: "MuPi", RowID: "spotify", IntervalMinutes: 60, ArtistSubscriptions: artistA + "\n" + artistB}))
	var items []store.SpotifyContentItem
	for _, id := range []string{"both", "onlyA", "onlyB"} {
		items = append(items, store.SpotifyContentItem{RowID: "spotify", ProviderType: "album", ProviderID: id, ProviderURI: "spotify:album:" + id, ProviderName: id})
	}
	_, err = db.ReconcileSpotifySyncItems(strings.Repeat("a", 64), false, items, "spotify")
	r.must(err)
	r.must(db.SaveSpotifySubscriptions(map[string]store.SpotifySubscription{
		"artist:" + artistA: {Items: []string{"album:both", "album:onlyA"}, Updated: "x"},
		"artist:" + artistB: {Items: []string{"album:both", "album:onlyB"}, Updated: "x"},
	}))
	_, err = db.InsertRadioStation("radio", store.RadioStation{Name: "Sender", DisplayName: "Sender", StreamURL: "https://radio.example/live"})
	r.must(err)
	return r
}

var artistA, artistB = strings.Repeat("A", 22), strings.Repeat("B", 22)

func (r childRig) must(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

func (r childRig) child(in childInput) string {
	r.Helper()
	id, err := r.a.changeChild(in)
	r.must(err)
	return id
}

func (r childRig) refused(in childInput) {
	r.Helper()
	if _, err := r.a.changeChild(in); err == nil {
		r.Fatalf("accepted: %+v", in)
	}
}

func (r childRig) profile(in parentProfileInput) {
	r.Helper()
	_, err := r.a.changeParentProfile(in)
	r.must(err)
}

// sees lists the Spotify entries and the other rows a child finds.
func (r childRig) sees(id string) string {
	r.Helper()
	r.profile(parentProfileInput{Action: "select", ID: id})
	var out []string
	for _, c := range r.a.profileHomeConfig().Categories {
		for _, row := range c.Rows {
			if row.Provider != "spotify" {
				out = append(out, row.ID)
				continue
			}
			items, err := r.db.ListSpotifyContentItems(row.ID)
			r.must(err)
			for _, item := range items {
				if profileSpotifyItemAllowed(row, item.ID) {
					out = append(out, item.ProviderID)
				}
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (r childRig) want(id, list string) {
	r.Helper()
	if got := r.sees(id); got != list {
		r.Errorf("%q sees %q, want %q", id, got, list)
	}
}

func TestChildLibraryOfItsOwn(t *testing.T) {
	r := newChildRig(t)
	const all = "both files manual1 manual2 nas onlyA onlyB pod radio"
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	ben := r.child(childInput{Action: "create", Name: "Ben", CopyFrom: "box"})
	r.profile(parentProfileInput{Action: "upsert", ID: "open", Name: "Offen"})
	r.want(leni, "files nas") // the box's own files belong to everybody
	r.want(ben, all)
	r.want("open", all)

	r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistA, "item:spotify-album-manual1", "row:radio"}})
	r.want(leni, "both files manual1 nas onlyA radio")
	// Edited while another child listens, and nothing changes for the others.
	r.want(ben, all)

	// Both have the album through different subscriptions.
	r.child(childInput{Action: "assign", ID: ben, Remove: []string{"sub:artist:" + artistB}})
	r.want(ben, "both files manual1 manual2 nas onlyA pod radio")
	r.child(childInput{Action: "assign", ID: ben, Remove: []string{"sub:artist:" + artistA}})
	r.want(ben, "files manual1 manual2 nas pod radio")
	r.want(leni, "both files manual1 nas onlyA radio")

	// Hidden for one child only.
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"hide:album:both"}})
	r.want(leni, "files manual1 nas onlyA radio")
	r.want("open", all)
	r.child(childInput{Action: "assign", ID: leni, Remove: []string{"hide:album:both"}})

	// What a parent adds for one child stays out of the others' sight.
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistB, "row:pod", "item:spotify-album-manual2"}, Private: true})
	r.want("open", "both files manual1 nas onlyA radio")
	r.want(leni, all)
	r.want("", all)

	r.refused(childInput{Action: "assign", ID: leni, Add: []string{"row:missing"}})
	r.refused(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:unknown"}})
	r.refused(childInput{Action: "assign", ID: "open", Add: []string{"row:radio"}})
	r.refused(childInput{Action: "create", Name: "leni"})
	r.refused(childInput{Action: "color", ID: leni, Color: "red"})

	// Turning it on starts with what the child sees now.
	on, off := true, false
	r.child(childInput{Action: "own", ID: "open", Own: &on})
	r.want("open", "both files manual1 nas onlyA radio")
	r.child(childInput{Action: "own", ID: "open", Own: &off})
	r.want("open", "both files manual1 nas onlyA radio")

	// A row removed from the box does not keep the lists from being saved.
	nav, err := r.db.LoadNavigation()
	r.must(err)
	nav.Categories[0].Rows = slices.DeleteFunc(nav.Categories[0].Rows, func(row store.Row) bool { return row.ID == "radio" })
	r.must(r.db.SaveNavigation(nav))
	restricted := true
	r.profile(parentProfileInput{Action: "library", ID: leni, LibraryRestricted: &restricted, LibraryRows: []string{"files", "radio"}})
	if got := r.a.parentalRuntimeSnapshot().Profiles[leni].LibraryRows; !slices.Equal(got, []string{"files"}) {
		t.Error("rows", got)
	}

	// The search follows the same rule for children without their own library.
	r.want("open", "both files manual1 nas onlyA")
	if s := r.a.mediaSearchScope(); s == nil || !s.allowsLocalPath("x") || !s.allowsSpotifyArtist("anybody") {
		t.Error("search of an open profile is restricted")
	}
}

func TestChildCardsOutsideTheLibrary(t *testing.T) {
	r := newChildRig(t)
	r.a.Player = testPlayer(t)
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"item:spotify-album-manual1"}})
	station := func() string {
		s, err := r.db.ListRadioStations("radio")
		r.must(err)
		return s[0].ID
	}()
	check := func(kind, id string, outside bool) {
		t.Helper()
		if got := r.a.outsideLibrary(kind, id); got != outside {
			t.Errorf("%s %s: outside=%t", kind, id, got)
		}
	}
	check("radio-station", station, false) // the box itself plays everything
	r.profile(parentProfileInput{Action: "select", ID: leni})
	check("spotify-album", "manual1", false)
	check("spotify-album", "manual2", true)
	check("spotify-playlist", "list", true)
	check("spotify-artist", artistA, true)
	check("local-folder", "anything", false)
	check("navigation-row", "files", false)
	check("navigation-row", "nas", false)
	check("navigation-row", "pod", true)
	check("radio-station", station, true)
	check("audible-book", "B000", true)
	check(jellyfinTargetType, "album:al1", true)
	check(audiobookshelfTargetType, "book", true)

	// With an artist of its own an album may belong to it, until the list of
	// albums is complete and says otherwise.
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistA}})
	check("spotify-artist", artistA, false) // the subscription itself
	check("spotify-artist", artistB, true)
	check("spotify-album", "both", false)
	check("spotify-album", "new", false)
	r.must(r.db.SetSpotifyCache(crawlCacheType, artistA, `{"albums":[{"id":"other"}],"complete":true}`, time.Hour))
	check("spotify-album", "other", false)
	check("spotify-album", "new", true)

	// The card itself: a short note, no sound.
	_, err := r.db.CreateRFIDBinding("", "AABBCCDD", "radio-station", station)
	r.must(err)
	r.a.handleRFIDTag(rfid.TagEvent{TagUID: "AABBCCDD", At: time.Now()})
	if m := r.a.uiMessage; m.Kind != "not_in_library" || !strings.Contains(m.Message, "Leni") || r.a.Player.Status().State == "playing" {
		t.Errorf("message %+v, player %s", m, r.a.Player.Status().State)
	}
	if err := r.a.runInputAction(store.InputAction{Do: "play", TargetType: "radio-station", Target: station}, "button"); err != errOutsideLibrary {
		t.Error("button", err)
	}

	// A profile restricted by 1.2.0 keeps playing its cards.
	restricted := true
	r.profile(parentProfileInput{Action: "upsert", ID: "old", Name: "Alt"})
	r.profile(parentProfileInput{Action: "library", ID: "old", LibraryRestricted: &restricted})
	r.profile(parentProfileInput{Action: "select", ID: "old"})
	check("radio-station", station, false)
}

func TestChildPodcastsKeepTheLargestWish(t *testing.T) {
	r := newChildRig(t)
	const feed = "https://pod.example/feed"
	mode := func(want string) {
		t.Helper()
		if got, _ := r.a.podcastPolicy(feed); got != want {
			t.Errorf("mode %q, want %q", got, want)
		}
	}
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	ben := r.child(childInput{Action: "create", Name: "Ben"})
	r.child(childInput{Action: "podcast", ID: leni, RowID: "pod", Mode: "10"})
	mode("off") // not in Leni's library
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"row:pod"}})
	r.child(childInput{Action: "assign", ID: ben, Add: []string{"row:pod"}})
	r.child(childInput{Action: "podcast", ID: ben, RowID: "pod", Mode: "1"})
	mode("10")
	r.profile(parentProfileInput{Action: "select", ID: ben})
	mode("10")
	r.profile(parentProfileInput{Action: "delete", ID: leni})
	mode("1")
	r.refused(childInput{Action: "podcast", ID: ben, RowID: "pod", Mode: "2"})
	r.refused(childInput{Action: "podcast", ID: ben, RowID: "radio", Mode: "1"})

	// The setting of the row counts for a child without one of its own, and
	// while no child has the podcast.
	nav, err := r.db.LoadNavigation()
	r.must(err)
	nav.Categories[0].Rows[4].OfflineCacheMode = "10"
	r.must(r.db.SaveNavigation(nav))
	mode("1")
	r.child(childInput{Action: "podcast", ID: ben, RowID: "pod", Mode: "off"})
	mode("off")
	mia := r.child(childInput{Action: "create", Name: "Mia"})
	r.child(childInput{Action: "assign", ID: mia, Add: []string{"row:pod"}})
	mode("10")
	r.child(childInput{Action: "assign", ID: mia, Remove: []string{"row:pod"}})
	mode("off")
	r.child(childInput{Action: "assign", ID: ben, Remove: []string{"row:pod"}})
	mode("10")

	// An episode any child has begun is in use.
	r.must(r.db.SaveProgress(store.Progress{Provider: "podcast", AccountID: store.ProfileProgressAccount(ben, "podcast", ""), MediaID: "ep", PositionMS: 60000, DurationMS: 600000, UpdatedAt: time.Now()}))
	if used, err := r.db.PodcastInUse("ep"); err != nil || !used {
		t.Error("episode in use", used, err)
	}
}

func TestChildBin(t *testing.T) {
	r := newChildRig(t)
	trusted := false
	r.a.alarms.clockSynced = func() bool { return trusted }
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	r.child(childInput{Action: "color", ID: leni, Color: "#00FF00"})
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"item:spotify-album-manual1"}})
	account := store.ProfileProgressAccount(leni, "local", "")
	r.must(r.db.SaveProgress(store.Progress{Provider: "local", AccountID: account, MediaID: "book", PositionMS: 60000, DurationMS: 600000, UpdatedAt: time.Now()}))
	has := func() bool {
		_, _, _, found, err := r.db.GetProgress("local", account, "book")
		r.must(err)
		return found
	}
	r.profile(parentProfileInput{Action: "delete", ID: leni})
	if again := r.child(childInput{Action: "create", Name: "Leni"}); again == leni {
		t.Fatal("a new child got the place of the one in the bin")
	}
	r.refused(childInput{Action: "restore", ID: leni}) // the name is taken
	r.child(childInput{Action: "restore", ID: leni, Name: "Leni 1"})
	r.want(leni, "files manual1 nas")
	if v, err := r.a.childrenView(); err != nil || v["children"].([]childSummary)[0].Color != "#00FF00" || !has() {
		t.Error("restored without its things", v, err)
	}
	r.refused(childInput{Action: "color", ID: "leni-2", Color: "#00FF00"}) // taken
	r.profile(parentProfileInput{Action: "select", ID: ""})
	trusted = true
	r.profile(parentProfileInput{Action: "delete", ID: leni})

	r.a.alarms.trusted, trusted = false, false
	r.must(r.db.SaveClockSetBoot(""))
	later := time.Now().Add(31 * 24 * time.Hour)
	bin := func() int {
		libs, err := r.db.LoadChildLibraries()
		r.must(err)
		return len(libs.Bin)
	}
	r.a.purgeChildBin(later)
	if bin() != 1 {
		t.Fatal("removed for good without knowing the time")
	}
	trusted = true
	r.a.purgeChildBin(time.Now().Add(29 * 24 * time.Hour))
	if bin() != 1 || !has() {
		t.Fatal("removed for good too early")
	}
	r.a.purgeChildBin(later)
	if bin() != 0 || has() {
		t.Fatal("still there after 30 days")
	}

	// Removed while the box did not know the time: the 30 days begin when it
	// does, however wrong the clock was.
	mia := r.child(childInput{Action: "create", Name: "Mia"})
	r.a.alarms.trusted, trusted = false, false
	r.must(r.db.SaveClockSetBoot(""))
	r.profile(parentProfileInput{Action: "delete", ID: mia})
	trusted = true
	r.a.purgeChildBin(later)
	r.a.purgeChildBin(later.Add(29 * 24 * time.Hour))
	if bin() != 1 {
		t.Fatal("removed for good too early after a wrong clock")
	}
	r.a.purgeChildBin(later.Add(31 * 24 * time.Hour))
	if bin() != 0 {
		t.Fatal("never removed")
	}

	// An older release does not know the bin and may use the ID again.
	other := r.child(childInput{Action: "create", Name: "Ben"})
	r.profile(parentProfileInput{Action: "delete", ID: other})
	state, err := r.db.LoadParentalRuntime()
	r.must(err)
	state.Profiles[other] = store.NormalizeParentalProfile(store.ParentalProfile{Name: "Neu"})
	r.must(r.db.SaveParentalRuntime(state))
	fresh := &API{Store: r.db}
	fresh.alarms.clockSynced = func() bool { return true }
	fresh.purgeChildBin(later)
	if state, _ = r.db.LoadParentalRuntime(); state.Profiles[other].Name != "Neu" || bin() != 0 {
		t.Error("a child in use was removed", state.Profiles)
	}
}

func TestChildRestoreKeepsUnknownChildrenInTheBin(t *testing.T) {
	r := newChildRig(t)
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"item:spotify-album-manual1"}})
	backup := filepath.Join(t.TempDir(), "backup.db")
	r.must(r.db.Snapshot(backup))
	r.child(childInput{Action: "assign", ID: leni, Remove: []string{"item:spotify-album-manual1"}})
	ben := r.child(childInput{Action: "create", Name: "Ben"})
	r.child(childInput{Action: "assign", ID: ben, Add: []string{"item:spotify-album-manual2"}})
	account := store.ProfileProgressAccount(ben, "local", "")
	r.must(r.db.SaveProgress(store.Progress{Provider: "local", AccountID: account, MediaID: "book", PositionMS: 60000, DurationMS: 600000, UpdatedAt: time.Now()}))

	kept := r.a.keepChildren(time.Now())
	r.must(r.a.swapDatabase(func() error { return r.db.RestoreSnapshot(backup) }))
	r.a.binMissingChildren(kept)
	r.want(leni, "files manual1 nas") // as in the backup
	if _, ok := r.a.parentalRuntimeSnapshot().Profiles[ben]; ok {
		t.Fatal("Ben is not in the backup")
	}
	r.child(childInput{Action: "restore", ID: ben})
	r.want(ben, "files manual2 nas")
	if _, _, _, found, err := r.db.GetProgress("local", account, "book"); err != nil || !found {
		t.Error("progress lost", err)
	}
}

func TestChildArchiveCarriesTheLibrary(t *testing.T) {
	r := newChildRig(t)
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistA, "row:pod"}})
	r.child(childInput{Action: "podcast", ID: leni, RowID: "pod", Mode: "3"})
	archive, err := r.a.exportProfileArchive(leni)
	r.must(err)
	_, err = r.a.restoreProfileArchive(profileArchiveRestore{ID: "copy", Name: "Kopie", Archive: archive})
	r.must(err)
	r.want("copy", "both files nas onlyA pod")
	r.must(r.db.SaveSpotifySmartSync(store.SpotifySmartSyncConfig{Prefix: "MuPi", RowID: "spotify", IntervalMinutes: 60}))
	if _, err = r.a.restoreProfileArchive(profileArchiveRestore{ID: "third", Name: "Drei", Archive: archive}); err == nil {
		t.Error("restored with a subscription the box does not have")
	}
	// Without a library of its own an older release can read the archive.
	r.profile(parentProfileInput{Action: "select", ID: ""})
	r.profile(parentProfileInput{Action: "upsert", ID: "plain", Name: "Einfach"})
	archive, err = r.a.exportProfileArchive("plain")
	r.must(err)
	if raw, _ := json.Marshal(archive); bytes.Contains(raw, []byte(`"library":`)) {
		t.Error("unknown field for older releases")
	}
}

func TestChildLibrariesNeedTheAdministration(t *testing.T) {
	r := newChildRig(t)
	h := r.a.Handler()
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	for _, action := range []string{"create", "color", "own", "assign", "podcast", "restore", "purge"} {
		body, _ := json.Marshal(childInput{Action: action, ID: leni, Name: "X"})
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/admin/parental/children", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Errorf("%s without the administration: %d", action, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/parental/children", nil))
	if w.Code != 401 {
		t.Error("list", w.Code)
	}
}

// What a subscription no longer delivers stays on the box until a parent
// decides. Until then nobody gains or loses it.
func TestChildKeepsWhatASubscriptionDrops(t *testing.T) {
	const others = "both files manual1 manual2 nas onlyB pod radio"
	for _, way := range []string{"sync", "renamed", "remove"} {
		t.Run(way, func(t *testing.T) {
			r := newChildRig(t)
			leni := r.child(childInput{Action: "create", Name: "Leni"})
			ben := r.child(childInput{Action: "create", Name: "Ben"})
			r.profile(parentProfileInput{Action: "upsert", ID: "open", Name: "Offen"})
			r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistA}, Private: true})
			r.child(childInput{Action: "assign", ID: ben, Add: []string{"sub:artist:" + artistA, "hide:album:onlyA"}})
			r.want("open", others)
			if way == "renamed" {
				r.must(r.db.UpdateSpotifyContentItemDisplayName("spotify-album-onlyA", "Neuer Name"))
			}
			if way != "remove" {
				cfg, err := r.db.LoadSpotifySmartSync()
				r.must(err)
				plan, err := r.db.SpotifySubscriptions()
				r.must(err)
				items := map[string][]string{"artist:" + artistA: {"album:both"}}
				left := []store.SpotifyContentItem{{RowID: "spotify", ProviderType: "album", ProviderID: "both", ProviderURI: "spotify:album:both", ProviderName: "both"}}
				if way == "renamed" { // still delivered, but no longer Smart Sync's
					items["artist:"+artistA] = []string{"album:both", "album:onlyA"}
					left = append(left, store.SpotifyContentItem{RowID: "spotify", ProviderType: "album", ProviderID: "onlyA", ProviderURI: "spotify:album:onlyA", ProviderName: "onlyA"})
				}
				_, err = r.a.applySmartSync("account", cfg, syncSettingsRevision(cfg, plan), left, nil, syncSources{Items: items})
				r.must(err)
			} else {
				h := r.a.Handler()
				body := bytes.NewReader([]byte(`{"action":"remove","id":"artist:` + artistA + `"}`))
				req := httptest.NewRequest("POST", "/api/admin/spotify/smart-sync/subscriptions", body)
				req.Header.Set("Content-Type", "application/json")
				req.AddCookie(adminSessionForTest(t, h))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			r.want(leni, "both files nas onlyA")
			r.want(ben, "both files nas")
			r.want("open", others)
		})
	}
}

// An older release removes a child without its library. Whoever gets the ID
// next starts afresh.
func TestNewChildDoesNotInheritAnOldLibrary(t *testing.T) {
	r := newChildRig(t)
	leni := r.child(childInput{Action: "create", Name: "Leni"})
	r.child(childInput{Action: "assign", ID: leni, Add: []string{"sub:artist:" + artistA, "row:pod"}})
	r.child(childInput{Action: "podcast", ID: leni, RowID: "pod", Mode: "all"})
	forget := func() {
		t.Helper()
		state, err := r.db.LoadParentalRuntime()
		r.must(err)
		delete(state.Profiles, leni)
		r.must(r.db.SaveParentalRuntime(state))
		r.a = &API{Store: r.db}
	}
	clean := func(after string) {
		t.Helper()
		libs, err := r.db.LoadChildLibraries()
		r.must(err)
		if l := libs.Children[leni]; l.Own || len(l.Subscriptions)+len(l.Podcasts) > 0 {
			t.Errorf("%s: %+v", after, l)
		}
	}
	libs, err := r.db.LoadChildLibraries()
	r.must(err)
	r.profile(parentProfileInput{Action: "upsert", ID: "plain", Name: "Einfach"})
	archive, err := r.a.exportProfileArchive("plain")
	r.must(err)
	forget()
	r.profile(parentProfileInput{Action: "upsert", ID: leni, Name: "Neu"})
	clean("upsert")
	forget()
	state, err := r.db.LoadParentalRuntime()
	r.must(err)
	r.must(r.db.SaveProfilesAndLibraries(state, libs))
	r.a = &API{Store: r.db}
	_, err = r.a.restoreProfileArchive(profileArchiveRestore{ID: leni, Name: "Archiv", Archive: archive})
	r.must(err)
	clean("archive")
}
