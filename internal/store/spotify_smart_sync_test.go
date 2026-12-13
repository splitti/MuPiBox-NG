package store

import "testing"

func TestSpotifySmartSyncManualItemsPreserved(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []Row{{ID: "manual", Provider: "spotify", Labels: map[string]string{"de": "Manual"}}, {ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = s.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	if _, e = s.InsertSpotifyContentItem(SpotifyContentItem{RowID: "manual", ProviderType: "album", ProviderID: "one", ProviderName: "Original", DisplayName: "Custom title"}); e != nil {
		t.Fatal(e)
	}
	items := []SpotifyContentItem{{ProviderType: "album", ProviderID: "one", ProviderName: "Remote"}, {ProviderType: "album", ProviderID: "two", ProviderName: "New"}}
	added, existing, e := s.ImportSpotifySyncItems("sync", items)
	if e != nil || added != 1 || existing != 1 {
		t.Fatal(added, existing, e)
	}
	original, found, e := s.FindSpotifyContentItemByProvider("album", "one")
	if e != nil || !found || original.RowID != "manual" || original.DisplayName != "Custom title" {
		t.Fatal(original, e)
	}
	items = append(items, SpotifyContentItem{ProviderType: "album", ProviderID: "three", ProviderName: "Rollback"}, SpotifyContentItem{ProviderType: "bad"})
	if _, _, e = s.ImportSpotifySyncItems("sync", items); e == nil {
		t.Fatal("invalid import accepted")
	}
	if _, found, e = s.FindSpotifyContentItemByProvider("album", "three"); e != nil || found {
		t.Fatal("partial insert", found, e)
	}
	if _, _, e = s.ImportSpotifySyncItems("missing", items[:1]); e == nil {
		t.Fatal("missing row accepted")
	}
}

func TestSpotifyManagedReconciliationPreservesManualChanges(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = s.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	scope := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mk := func(id, title string) SpotifyContentItem {
		return SpotifyContentItem{RowID: "sync", ProviderType: "album", ProviderID: id, ProviderURI: "spotify:album:" + id, ProviderName: title}
	}
	rows := []SpotifyContentItem{mk("keep", "Keep"), mk("edited", "Edit"), mk("remove", "Remove"), mk("deleted", "Delete")}
	result, e := s.ReconcileSpotifySyncItems(scope, true, rows)
	if e != nil || result.Added != 4 {
		t.Fatal(result, e)
	}
	if e = s.UpdateSpotifyContentItemDisplayName("spotify-album-edited", "My title"); e != nil {
		t.Fatal(e)
	}
	if e = s.DeleteSpotifyContentItem("spotify-album-deleted"); e != nil {
		t.Fatal(e)
	}
	result, e = s.ReconcileSpotifySyncItems(scope, true, []SpotifyContentItem{mk("keep", "Updated"), mk("deleted", "Delete")})
	if e != nil || result.Removed != 1 || result.Updated != 1 || result.Conflicts != 1 {
		t.Fatal(result, e)
	}
	for _, id := range []string{"keep", "edited"} {
		if _, found, e := s.FindSpotifyContentItemByProvider("album", id); e != nil || !found {
			t.Fatal(id, found, e)
		}
	}
	for _, id := range []string{"deleted", "remove"} {
		if _, found, e := s.FindSpotifyContentItemByProvider("album", id); e != nil || found {
			t.Fatal(id, found, e)
		}
	}
	edited, _, _ := s.FindSpotifyContentItemByProvider("album", "edited")
	if edited.DisplayName != "My title" {
		t.Fatal(edited)
	}
	other := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	result, e = s.ReconcileSpotifySyncItems(other, true, nil)
	if e != nil || result.Removed != 0 {
		t.Fatal(result, e)
	}
	if _, found, e := s.FindSpotifyContentItemByProvider("album", "keep"); e != nil || !found {
		t.Fatal("other account removed", e)
	}
}

func TestSmartSyncArtistSpecValidation(t *testing.T) {
	rows, e := ParseSmartSyncArtists("artist1 all 2-10 abc,def\nartist2")
	if e != nil || len(rows) != 2 || rows[0].Groups != "album,single,compilation" || rows[0].From != 2 || rows[0].To != 10 || !rows[0].Excluded["def"] || rows[1].Groups != "album" {
		t.Fatal(rows, e)
	}
	for _, bad := range []string{"a weird", "a album 0-5", "a album 6-5", "a album all x,x", "a\na", "a album all x/y"} {
		if _, e := ParseSmartSyncArtists(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestSpotifySmartSyncExplicitConflictDecisions(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav := Navigation{Categories: []Category{{ID: "music", Labels: map[string]string{"de": "Music"}, Rows: []Row{{ID: "sync", Provider: "spotify", Labels: map[string]string{"de": "Sync"}}}}}}
	if e = s.SaveNavigation(nav); e != nil {
		t.Fatal(e)
	}
	scope := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	item := SpotifyContentItem{RowID: "sync", ProviderType: "album", ProviderID: "one", ProviderName: "Remote", ProviderURI: "spotify:album:one"}
	manual := item
	manual.DisplayName = "Manual"
	if _, e = s.InsertSpotifyContentItem(manual); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	conflicts, e := s.SpotifySyncConflicts()
	if e != nil || len(conflicts) != 1 || conflicts[0].CurrentTitle != "Manual" {
		t.Fatal(conflicts, e)
	}
	c := conflicts[0]
	if e = s.ResolveSpotifySyncConflict(other, c.ID, c.Revision, "adopt"); e == nil {
		t.Fatal("cross-account adoption")
	}
	if e = s.UpdateSpotifyContentItemDisplayName(c.ID, "Changed after report"); e != nil {
		t.Fatal(e)
	}
	if e = s.ResolveSpotifySyncConflict(scope, c.ID, c.Revision, "adopt"); e == nil {
		t.Fatal("stale adoption")
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	conflicts, _ = s.SpotifySyncConflicts()
	c = conflicts[0]
	if e = s.ResolveSpotifySyncConflict(scope, c.ID, c.Revision, "ignore"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	conflicts, _ = s.SpotifySyncConflicts()
	c = conflicts[0]
	if !c.Ignored {
		t.Fatal(c)
	}
	if e = s.ResolveSpotifySyncConflict(scope, c.ID, c.Revision, "adopt"); e != nil {
		t.Fatal(e)
	}
	current, _, _ := s.FindSpotifyContentItemByProvider("album", "one")
	if current.DisplayName != "Changed after report" {
		t.Fatal("decision modified media immediately")
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	current, _, _ = s.FindSpotifyContentItemByProvider("album", "one")
	if current.DisplayName != "Remote" {
		t.Fatal(current)
	}
	if e = s.DeleteSpotifyContentItem(c.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	conflicts, _ = s.SpotifySyncConflicts()
	c = conflicts[0]
	if c.Exists || !c.Ignored {
		t.Fatal(c)
	}
	if e = s.ResolveSpotifySyncConflict(scope, c.ID, c.Revision, "restore"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReconcileSpotifySyncItems(scope, false, []SpotifyContentItem{item}); e != nil {
		t.Fatal(e)
	}
	if _, found, e := s.FindSpotifyContentItemByProvider("album", "one"); e != nil || !found {
		t.Fatal(found, e)
	}
}
