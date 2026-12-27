package server

import (
	"context"
	"testing"
	"time"

	"mupibox/internal/store"
)

func smartSyncTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []store.Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = db.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	return db
}

// Whole runs: settings, collection, writing and what is remembered.
func TestSmartSyncRuns(t *testing.T) {
	db := smartSyncTestStore(t)
	a := &API{Store: db}
	cfg := store.SpotifySmartSyncConfig{Prefix: "MuPiBox", RowID: "sync", IntervalMinutes: 60, ImportAlbums: true, PinnedAlbums: "one"}
	save := func() {
		t.Helper()
		if e := db.SaveSpotifySmartSync(cfg); e != nil {
			t.Fatal(e)
		}
	}
	run := func() store.SpotifySmartSyncState {
		t.Helper()
		plan, e := db.SpotifySubscriptions()
		if e != nil {
			t.Fatal(e)
		}
		revision := syncSettingsRevision(cfg, plan)
		// As in startSpotifySmartSync: a vanished target falls back.
		for key, sub := range plan {
			if sub.RowID != "" && !db.SpotifyRowEnabled(sub.RowID) {
				sub.RowID = ""
				plan[key] = sub
			}
		}
		items, reports, sources, e := collectSmartSyncSources(context.Background(), fakeSyncCatalog{}, cfg, plan)
		if e != nil {
			t.Fatal(e)
		}
		result, e := a.applySmartSync("me", cfg, revision, items, reports, sources)
		if e != nil {
			t.Fatal(e)
		}
		return result
	}
	count := func() int {
		items, e := db.ListSpotifyContentItems("sync")
		if e != nil {
			t.Fatal(e)
		}
		return len(items)
	}
	save()

	// What 1.1.3 imported is bound to the whole configuration. A card added
	// before the first run must not turn it into conflicts.
	old, _, _, e := collectSmartSyncSources(context.Background(), fakeSyncCatalog{}, cfg)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ReconcileSpotifySyncItems(syncManifestScope("me", cfg), false, old, "sync"); e != nil {
		t.Fatal(e)
	}
	if e = db.KeepLegacySpotifySmartSync(); e != nil {
		t.Fatal(e)
	}
	cfg.PinnedAlbums = "one two"
	save()
	if st := run(); st.Status != "completed" || st.Conflicts != 0 || st.Orphans != 0 {
		t.Fatal(st)
	}
	all := count()

	// A vanished target row must not repeat the run for ever.
	plan, _ := db.SpotifySubscriptions()
	sub := plan["album:two"]
	sub.RowID = "gone"
	plan["album:two"] = sub
	if e = db.SaveSpotifySubscriptions(plan); e != nil {
		t.Fatal(e)
	}
	if st := run(); st.Status != "completed" {
		t.Fatal(st)
	}

	// Hiding removes the entry at once without a question; showing brings it back.
	sub, e = a.changeHidden(cfg, plan, "album:two", "album:two", true)
	if e != nil {
		t.Fatal(e)
	}
	plan["album:two"] = sub
	if e = db.SaveSpotifySubscriptions(plan); e != nil {
		t.Fatal(e)
	}
	if st := run(); count() != all-1 || st.Orphans != 0 || st.Conflicts != 0 {
		t.Fatal(count(), st)
	}
	cards, e := a.subscriptionCards()
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, card := range cards["cards"].([]subscriptionCard) {
		for _, entry := range card.Entries {
			if card.ID == "album:two" && entry.Hidden && entry.Title != "" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("hidden entry not shown as hidden", cards)
	}
	plan, _ = db.SpotifySubscriptions()
	sub, e = a.changeHidden(cfg, plan, "album:two", "album:two", false)
	if e != nil {
		t.Fatal(e)
	}
	plan["album:two"] = sub
	if e = db.SaveSpotifySubscriptions(plan); e != nil {
		t.Fatal(e)
	}
	if st := run(); count() != all || st.Conflicts != 0 {
		t.Fatal(count(), st)
	}
	if got := a.newSubscriptionItems(time.Now()); len(got) != 0 {
		t.Fatal("shown again counts as new", got)
	}

	// Paused: nothing is asked. Removed under "Expert": now it is.
	plan, _ = db.SpotifySubscriptions()
	sub = plan["album:two"]
	sub.Paused = true
	plan["album:two"] = sub
	if e = db.SaveSpotifySubscriptions(plan); e != nil {
		t.Fatal(e)
	}
	if st := run(); st.Orphans != 0 {
		t.Fatal(st)
	}
	cfg.PinnedAlbums = "one"
	save()
	if st := run(); st.Orphans != 1 || count() != all {
		t.Fatal(st, count())
	}
}

func TestNewMarkOnTheBoxExpires(t *testing.T) {
	db := smartSyncTestStore(t)
	a := &API{Store: db}
	now := time.Now().UTC()
	plan := map[string]store.SpotifySubscription{"artist:x": {New: map[string]string{
		"album:today": now.Format(time.RFC3339),
		"album:old":   now.Add(-subscriptionNewFor - time.Hour).Format(time.RFC3339),
	}}}
	if e := db.SaveSpotifySubscriptions(plan); e != nil {
		t.Fatal(e)
	}
	if got := a.newSubscriptionItems(now); !got["album:today"] || got["album:old"] {
		t.Fatal(got)
	}
}

func TestArtistExclusionsStayInTheSettingsLine(t *testing.T) {
	cfg := store.SpotifySmartSyncConfig{ArtistSubscriptions: "x1\nx2 single 1-3 a"}
	setArtistExclusion(&cfg, "x1", "b", true)
	setArtistExclusion(&cfg, "x2", "c", true)
	setArtistExclusion(&cfg, "x2", "a", false)
	if cfg.ArtistSubscriptions != "x1 album all b\nx2 single 1-3 c" {
		t.Fatal(cfg.ArtistSubscriptions)
	}
	setArtistExclusion(&cfg, "x1", "b", false)
	if _, e := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions); e != nil {
		t.Fatal(cfg.ArtistSubscriptions, e)
	}
}
