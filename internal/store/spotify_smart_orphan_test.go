package store

import (
	"strings"
	"testing"
)

func TestSmartSyncAsksInsteadOfRemovingAndKeepsItsHistory(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = s.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	oldScope, scope := strings.Repeat("a", 64), strings.Repeat("b", 64)
	mk := func(id string) SpotifyContentItem {
		return SpotifyContentItem{RowID: "sync", ProviderType: "album", ProviderID: id, ProviderURI: "spotify:album:" + id, ProviderName: id}
	}
	if _, e = s.ReconcileSpotifySyncItems(oldScope, false, []SpotifyContentItem{mk("one"), mk("two"), mk("edited")}); e != nil {
		t.Fatal(e)
	}
	if e = s.AdoptSpotifySyncScope(oldScope, scope); e != nil {
		t.Fatal(e)
	}
	counts, e := s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{mk("one")})
	if e != nil || counts.Removed != 0 || counts.Orphans != 2 || counts.Conflicts != 0 {
		t.Fatal(counts, e)
	}
	if e = s.UpdateSpotifyContentItemDisplayName("spotify-album-edited", "Mine"); e != nil {
		t.Fatal(e)
	}
	if e = s.ResolveSpotifySyncOrphan(scope, "spotify-album-edited", "remove"); e == nil {
		t.Fatal("removed an edited entry")
	}
	if e = s.ResolveSpotifySyncOrphan(oldScope, "spotify-album-two", "remove"); e == nil {
		t.Fatal("accepted a stale scope")
	}
	if e = s.ResolveSpotifySyncOrphan(scope, "spotify-album-two", "remove"); e != nil {
		t.Fatal(e)
	}
	items, e := s.ListSpotifyContentItems("sync")
	if e != nil || len(items) != 2 {
		t.Fatal(items, e)
	}
	left, e := s.SpotifySyncOrphans()
	if e != nil || len(left) != 1 {
		t.Fatal(left, e)
	}
}

func TestSmartSyncPausedEntriesAreNotAskedAbout(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = s.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	scope := strings.Repeat("c", 64)
	item := SpotifyContentItem{RowID: "sync", ProviderType: "album", ProviderID: "one", ProviderURI: "spotify:album:one", ProviderName: "one"}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	counts, e := s.ReconcileSpotifySyncItemsKeeping(scope, true, nil, map[string]bool{"album:one": true})
	if e != nil || counts.Orphans != 0 || counts.Removed != 0 {
		t.Fatal(counts, e)
	}
}
