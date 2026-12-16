package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestProfileArchiveRoundTripAndIsolation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	for _, in := range []parentProfileInput{{Action: "create", ID: "one", Name: "One"}, {Action: "create", ID: "two", Name: "Two"}, {Action: "select", ID: "two"}} {
		if _, err = a.changeParentProfile(in); err != nil {
			t.Fatal(err)
		}
	}
	pin := "1234"
	if _, err = a.changeParentProfile(parentProfileInput{Action: "pin", ID: "one", PIN: &pin}); err != nil {
		t.Fatal(err)
	}
	repo := store.ProfileProgressRepository{Store: db, Profile: "one"}
	if err = repo.PutProgressWithMetadata("audible", "", "B012345678", 35000, 120000, "B012345678", 0, false, "Book", "", "https://example.invalid/cover?secret=private-fixture", "Book"); err != nil {
		t.Fatal(err)
	}
	if err = db.PutProgress("audible", "", "B012345678", 91000, 120000, "B012345678", 0, false); err != nil {
		t.Fatal(err)
	}
	other := store.ProfileProgressRepository{Store: db, Profile: "two"}
	if err = other.PutProgress("audible", "", "B012345678", 76000, 120000, "B012345678", 0, false); err != nil {
		t.Fatal(err)
	}
	if err = db.MarkListeningStatus(store.ProfileListeningKey("one", "audible|audible-book|B012345678"), "completed"); err != nil {
		t.Fatal(err)
	}
	item := HomeItem{ID: "book", Title: "Book", Provider: "audible", PlaybackTarget: &PlaybackTarget{Provider: "audible", Type: "audible-book", ID: "B012345678", Cover: "https://example.invalid/cover?secret=private-fixture"}}
	raw, _ := json.Marshal(item)
	if _, err = db.ToggleProfileFavorite("one", favoriteKey(item), string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err = a.exportProfileArchive("two"); err == nil {
		t.Fatal("active profile exported")
	}
	archive, err := a.exportProfileArchive("one")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(archive)
	if !archive.PINRequired || archive.Profile.PINHash != "" || strings.Contains(string(data), "private-fixture") || strings.Contains(string(data), "pin_hash") || strings.Contains(string(data), "91000") || strings.Contains(string(data), "76000") {
		t.Fatalf("private/shared data leaked")
	}
	if len(archive.Data.Progress) != 1 || len(archive.Data.History) != 1 || len(archive.Data.Favorites) != 1 || len(archive.Data.Overrides) != 1 || archive.Excluded != 0 {
		t.Fatalf("incomplete export: %+v", archive.Data)
	}
	in := profileArchiveRestore{ID: "copy", Name: "Copy", Archive: archive}
	if _, err = a.restoreProfileArchive(in); err == nil {
		t.Fatal("PIN protection was lost")
	}
	in.PIN = "9876"
	if _, err = a.restoreProfileArchive(in); err != nil {
		t.Fatal(err)
	}
	if _, err = a.restoreProfileArchive(in); err == nil {
		t.Fatal("overwrote existing profile")
	}
	restored := store.ProfileProgressRepository{Store: db, Profile: "copy"}
	pos, _, _, found, err := restored.GetProgress("audible", "", "B012345678")
	if err != nil || !found || pos != 35000 {
		t.Fatal("restore lost progress", err)
	}
	history, err := db.ListListeningHistoryForProfile("copy")
	if err != nil || len(history) != 1 || history[0].PositionMS != 35000 {
		t.Fatal("history restore", err)
	}
	favorites, err := db.ListProfileFavorites("copy")
	if err != nil || len(favorites) != 1 {
		t.Fatal("favorites restore", err)
	}
	marks, err := db.ListeningOverridesForProfile("copy")
	if err != nil || marks["audible|audible-book|B012345678"] != "completed" {
		t.Fatal("marks restore", err)
	}
	fresh := &API{Store: db}
	state := fresh.parentalRuntimeSnapshot()
	if state.ActiveProfile != "two" || state.Profiles["copy"].PINHash == "" || state.Profiles["copy"].PINHash == state.Profiles["one"].PINHash {
		t.Fatal("profile state leaked or PIN not re-created")
	}
	pos, _, _, _, _ = other.GetProgress("audible", "", "B012345678")
	if pos != 76000 {
		t.Fatal("other profile changed")
	}
}
func TestProfileArchiveMissingReferencesAndAuth(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	mux := a.Handler()
	for _, req := range []*httptest.ResponseRecorder{func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/parental/profiles/one/archive", nil))
		return w
	}(), func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/admin/parental/profiles/restore", strings.NewReader("{}")))
		return w
	}()} {
		if req.Code != 401 && req.Code != 409 {
			t.Fatalf("unauthenticated route returned %d", req.Code)
		}
	}
	in := profileArchiveRestore{ID: "missing", Name: "Missing", Archive: profileArchive{Schema: 1, Profile: store.ParentalProfile{Name: "Source"}, Data: store.ProfileArchiveData{Progress: []store.Progress{{Provider: "local", MediaID: strings.Repeat("a", 32), ContextID: strings.Repeat("b", 32), PositionMS: 1000, DurationMS: 2000, UpdatedAt: time.Now()}}}}}
	if _, err = a.restoreProfileArchive(in); err == nil {
		t.Fatal("missing local media accepted")
	}
	if _, ok := a.parentalRuntimeSnapshot().Profiles["missing"]; ok {
		t.Fatal("failed restore created profile")
	}
	in.Archive.Data.Progress = nil
	in.Archive.Profile.PINHash = "untrusted"
	if _, err = a.restoreProfileArchive(in); err == nil {
		t.Fatal("imported PIN hash")
	}
}
