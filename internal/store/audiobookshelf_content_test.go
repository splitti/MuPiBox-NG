package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func openFileStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func addBook(t *testing.T, s *Store, row, book string) AudiobookshelfContentItem {
	t.Helper()
	item, err := s.InsertAudiobookshelfContent(AudiobookshelfContentItem{RowID: row, BookID: book, LibraryID: "lib", Title: "Buch " + book})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func TestAudiobookshelfContentSurvivesNavigationAndBackup(t *testing.T) {
	dir := t.TempDir()
	s := openFileStore(t, filepath.Join(dir, "a.db"))
	nav := Navigation{Categories: []Category{{ID: "hoeren", Labels: map[string]string{"de": "Hören", "en": "Listen"}, Rows: []Row{{ID: "buecher", Provider: "audiobookshelf"}}}}}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	first, second := addBook(t, s, "buecher", "b1"), addBook(t, s, "buecher", "b2")
	if first.SortOrder != 1 || second.SortOrder != 2 {
		t.Fatalf("order %d %d", first.SortOrder, second.SortOrder)
	}
	if _, err := s.InsertAudiobookshelfContent(AudiobookshelfContentItem{RowID: "buecher", BookID: "b1", LibraryID: "lib", Title: "x"}); !errors.Is(err, ErrAudiobookshelfContentExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.InsertAudiobookshelfContent(AudiobookshelfContentItem{RowID: "buecher", BookID: "b3", Title: "x"}); err == nil {
		t.Fatal("book without library accepted")
	}
	if err := s.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if items, err := s.ListAudiobookshelfContent("buecher"); err != nil || len(items) != 2 {
		t.Fatalf("saving the navigation changed the books: %v %v", items, err)
	}
	if _, err := s.CreateRFIDBinding("", "AABB", "audiobookshelf-book", "b1"); err != nil {
		t.Fatal(err)
	}
	full, portable := filepath.Join(dir, "full.db"), filepath.Join(dir, "portable.db")
	if err := s.Snapshot(full); err != nil {
		t.Fatal(err)
	}
	if err := s.SnapshotContentOnly(portable); err != nil {
		t.Fatal(err)
	}
	for path, cards := range map[string]int{full: 1, portable: 0} {
		target := openFileStore(t, path+".target")
		restore := target.RestoreSnapshot
		if path == portable {
			restore = target.RestoreContentSnapshot
		}
		if err := restore(path); err != nil {
			t.Fatal(err)
		}
		items, err := target.ListAudiobookshelfContent("")
		if err != nil || len(items) != 2 {
			t.Fatalf("%s: books %v %v", path, items, err)
		}
		bindings, err := target.ListRFIDBindings()
		if err != nil || len(bindings) != cards {
			t.Fatalf("%s: cards %v %v", path, bindings, err)
		}
	}
	if err := s.DeleteAudiobookshelfContent(first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAudiobookshelfContent(first.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second delete: %v", err)
	}
}

func rfidRows(t *testing.T, s *Store) (main, extra int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM rfid_bindings),(SELECT COUNT(*) FROM rfid_bindings_extra)`).Scan(&main, &extra); err != nil {
		t.Fatal(err)
	}
	return main, extra
}

func TestRFIDExtraTargetsBehaveLikeOneList(t *testing.T) {
	s := openRFIDTestStore(t)
	book, err := s.CreateRFIDBinding("reader", "aa:bb", "audiobookshelf-book", "b1")
	if err != nil {
		t.Fatal(err)
	}
	if main, extra := rfidRows(t, s); main != 0 || extra != 1 {
		t.Fatalf("rows %d %d", main, extra)
	}
	if _, err := s.CreateRFIDBinding("", "AABB", "local-folder", "f"); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("same card, other table: %v", err)
	}
	if _, err := s.CreateRFIDRewardBinding("", "AABB", "Bonus", 10); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("same card as reward: %v", err)
	}
	folder, err := s.CreateRFIDBinding("", "CCDD", "local-folder", "f")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRFIDBinding("", "CCDD", "audiobookshelf-book", "b2"); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("taken card for a book: %v", err)
	}
	if _, err := s.RebindRFIDBinding(book.ID, "CCDD", "audiobookshelf-book", "b1"); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("rebind onto a taken card: %v", err)
	}
	// Book -> folder -> book on another card, keeping reader and creation time.
	moved, err := s.UpdateRFIDBinding(book.ID, "local-folder", "f2")
	if err != nil || moved.TargetID != "f2" || moved.ReaderID != "reader" || !moved.CreatedAt.Equal(book.CreatedAt) {
		t.Fatalf("to folder %+v %v", moved, err)
	}
	if main, extra := rfidRows(t, s); main != 2 || extra != 0 {
		t.Fatalf("rows %d %d", main, extra)
	}
	moved, err = s.RebindRFIDBinding(book.ID, "EEFF", "audiobookshelf-book", "b3")
	if err != nil || moved.ID != "rfid-EEFF" || moved.TargetType != "audiobookshelf-book" {
		t.Fatalf("to book %+v %v", moved, err)
	}
	if _, found, err := s.GetRFIDBindingByTagUID("AABB"); found || err != nil {
		t.Fatalf("old card still bound: %v %v", found, err)
	}
	// A card can become a reward and come back.
	reward, err := s.ChangeRFIDCardAction(moved.ID, "reward-daily-time", "daily-time", "Bonus", 15, true)
	if err != nil || reward.TargetType != "reward-daily-time" {
		t.Fatalf("reward %+v %v", reward, err)
	}
	if card, err := s.GetRFIDRewardCard(moved.ID); err != nil || card.Minutes != 15 {
		t.Fatalf("reward card %+v %v", card, err)
	}
	if _, err := s.ChangeRFIDCardAction(moved.ID, "audiobookshelf-book", "b3", "", 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetRFIDRewardCard(moved.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("reward left behind: %v", err)
	}
	if list, err := s.ListRFIDBindings(); err != nil || len(list) != 2 {
		t.Fatalf("list %v %v", list, err)
	}
	if err := s.DeleteRFIDBinding(moved.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRFIDBinding(folder.ID); err != nil {
		t.Fatal(err)
	}
	if main, extra := rfidRows(t, s); main+extra != 0 {
		t.Fatalf("rows left %d %d", main, extra)
	}
	if _, err := s.UpdateRFIDBinding("rfid-0000", "audiobookshelf-book", "b"); err == nil {
		t.Fatal("unknown binding updated")
	}
}

// After a rollback an older version may bind the same card to something else.
func TestRFIDCardBoundInAnOlderVersionWins(t *testing.T) {
	for name, act := range map[string]func(*Store) error{
		"delete": func(s *Store) error { return s.DeleteRFIDBinding("rfid-AABB") },
		"rebind": func(s *Store) error {
			_, err := s.RebindRFIDBinding("rfid-AABB", "CCDD", "radio-station", "r1")
			return err
		},
		"to book": func(s *Store) error {
			_, err := s.UpdateRFIDBinding("rfid-AABB", "audiobookshelf-book", "b9")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openRFIDTestStore(t)
			if _, err := s.CreateRFIDBinding("", "AABB", "audiobookshelf-book", "b1"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO rfid_bindings(id,tag_uid,target_type,target_id,created_at,updated_at) VALUES('rfid-AABB','AABB','radio-station','r1','2026-12-25T00:00:00Z','2026-12-25T00:00:00Z')`); err != nil {
				t.Fatal(err)
			}
			b, found, err := s.GetRFIDBindingByTagUID("AABB")
			if err != nil || !found || b.TargetType != "radio-station" {
				t.Fatalf("got %+v %v %v", b, found, err)
			}
			if list, _ := s.ListRFIDBindings(); len(list) != 1 {
				t.Fatalf("list %v", list)
			}
			if err := act(s); err != nil {
				t.Fatal(err)
			}
			b, found, _ = s.GetRFIDBindingByTagUID("AABB")
			if name == "to book" {
				if !found || b.TargetID != "b9" {
					t.Fatalf("got %+v", b)
				}
			} else if found {
				t.Fatalf("the hidden book came back: %+v", b)
			}
		})
	}
}

func TestBlockedAudiobookshelfIsStoredApart(t *testing.T) {
	s := openRFIDTestStore(t)
	box := defaultBoxSettingsForTest()
	box.ParentalControl.BlockedProviders = []string{"spotify", "audiobookshelf"}
	if err := s.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
	raw := func() (known, extra string) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COALESCE(json_extract(value,'$.parental_control.blocked_providers'),''),COALESCE(json_extract(value,'$.parental_control.blocked_providers_extra'),'') FROM settings WHERE key='box.settings'`).Scan(&known, &extra); err != nil {
			t.Fatal(err)
		}
		return known, extra
	}
	if known, extra := raw(); known != `["spotify"]` || extra != `["audiobookshelf"]` {
		t.Fatalf("stored %s %s", known, extra)
	}
	got, _, err := s.LoadBoxSettings()
	if err != nil || !slices.Equal(got.ParentalControl.BlockedProviders, []string{"audiobookshelf", "spotify"}) || got.ParentalControl.BlockedProvidersExtra != nil {
		t.Fatalf("loaded %+v %v", got.ParentalControl, err)
	}
	// What a still newer version stored is neither enforced nor lost.
	if _, err := s.db.Exec(`UPDATE settings SET value=json_set(value,'$.parental_control.blocked_providers_extra',json('["audiobookshelf","from-the-future"]')) WHERE key='box.settings'`); err != nil {
		t.Fatal(err)
	}
	s.invalidateBoxSettingsCache()
	got, _, err = s.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	got.ParentalControl.BlockedProviders = nil // unblock everything
	if err := s.SaveBoxSettings(got); err != nil {
		t.Fatal(err)
	}
	if known, extra := raw(); known != "" || extra != `["from-the-future"]` {
		t.Fatalf("stored after unblocking %s %s", known, extra)
	}
}

func TestProfileArchiveCarriesAudiobooks(t *testing.T) {
	s := openRFIDTestStore(t)
	state := NormalizeParentalRuntime(ParentalRuntimeState{Profiles: map[string]ParentalProfile{"one": {Name: "One"}}})
	if err := s.SaveParentalRuntime(state); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAudiobookPosition("one", "b1", AudiobookPosition{Title: "Buch", Library: "lib", Current: 12, Duration: 100, At: 5, Pending: true}); err != nil {
		t.Fatal(err)
	}
	data, err := s.ExportProfileData("one")
	if err != nil || data.Audiobooks["b1"].Current != 12 {
		t.Fatalf("export %+v %v", data, err)
	}
	state.Profiles["two"] = ParentalProfile{Name: "Two"}
	if err := s.RestoreProfileData(state, "two", data, ChildLibraries{}); err != nil {
		t.Fatal(err)
	}
	two, err := s.AudiobookPositions("two")
	if err != nil || two["b1"].Current != 12 || two["b1"].Pending {
		t.Fatalf("imported %+v %v", two, err)
	}
	if one, _ := s.AudiobookPositions("one"); !one["b1"].Pending {
		t.Fatalf("source changed %+v", one)
	}
	for name, bad := range map[string]map[string]AudiobookPosition{
		"path":    {"../x": {Current: 1, At: 1}},
		"minus":   {"b": {Current: -1, At: 1}},
		"title":   {"b": {Title: strings.Repeat("x", 1001), At: 1}},
		"undated": {"b": {Current: 1, At: 0}},
	} {
		if err := (ProfileArchiveData{Audiobooks: bad}).Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
