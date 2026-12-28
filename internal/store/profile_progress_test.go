package store

import "testing"

func TestProfileProgressIsolation(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for i, id := range []string{"", "one", "two"} {
		r := ProfileProgressRepository{Store: s, Profile: id}
		if e := r.PutProgress("local", "", "track", int64(10000+i*10000), 100000, "folder", 0, false); e != nil {
			t.Fatal(e)
		}
	}
	for i, id := range []string{"", "one", "two"} {
		r := ProfileProgressRepository{Store: s, Profile: id}
		pos, _, _, found, e := r.GetProgress("local", "", "track")
		if e != nil || !found || pos != int64(10000+i*10000) {
			t.Fatalf("%s %d %v %v", id, pos, found, e)
		}
		rows, e := s.ListRecentProgressForProfile(id, 10)
		if e != nil || len(rows) != 1 || rows[0].PositionMS != pos || rows[0].AccountID != "" {
			t.Fatalf("%s %+v %v", id, rows, e)
		}
		h, e := s.ListListeningHistoryForProfile(id)
		if e != nil || len(h) != 1 || h[0].PositionMS != pos {
			t.Fatalf("%s %+v %v", id, h, e)
		}
	}
	key := "local-library|local-folder|folder"
	if e := s.MarkListeningStatus(ProfileListeningKey("one", key), "completed"); e != nil {
		t.Fatal(e)
	}
	if e := s.RememberCompletedAlbum(ProfileListeningKey("one", key)); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"", "one", "two"} {
		marks, e := s.ListeningOverridesForProfile(id)
		if e != nil {
			t.Fatal(e)
		}
		if (marks[key] == "completed") != (id == "one") {
			t.Fatalf("%s %+v", id, marks)
		}
	}
	if _, e := s.ResetListeningHistory("", ""); e != nil {
		t.Fatal(e)
	}
	h, e := s.ListListeningHistoryForProfile("one")
	if e != nil || len(h) != 1 {
		t.Fatalf("box reset removed profile: %+v %v", h, e)
	}
	if e := s.SaveProfilesAndLibraries(ParentalRuntimeState{}, ChildLibraries{}, "one"); e != nil {
		t.Fatal(e)
	}
	rows, e := s.ListRecentProgressForProfile("one", 10)
	if e != nil || len(rows) != 0 {
		t.Fatalf("deletion: %+v %v", rows, e)
	}
	rows, e = s.ListRecentProgressForProfile("two", 10)
	if e != nil || len(rows) != 1 {
		t.Fatalf("other profile lost: %+v %v", rows, e)
	}
}

func TestProfileAudibleProgressNeverEntersCloudPushQueue(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.SetAudibleCloudPosition("book", 10000); e != nil {
		t.Fatal(e)
	}
	r := ProfileProgressRepository{Store: s, Profile: "child"}
	if r.AudibleCloudSync() {
		t.Fatal("child profile syncs cloud")
	}
	if e = r.PutProgress("audible", "", "book", 45000, 120000, "book", 0, false); e != nil {
		t.Fatal(e)
	}
	pending, e := s.PendingAudiblePositions(10)
	if e != nil || len(pending) != 0 {
		t.Fatalf("profile leaked to cloud push: %+v %v", pending, e)
	}
	if _, found, e := s.LoadProgress("audible", "", "book"); e != nil || found {
		t.Fatal("shared account checkpoint overwritten")
	}
	rows, e := s.ListRecentProgressForProfile("child", 10)
	if e != nil || len(rows) != 1 || rows[0].PositionMS != 45000 {
		t.Fatalf("profile resume: %+v %v", rows, e)
	}
}

func TestProfileListeningHistoryResetOnlySelectedProfile(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	key := "local-library|local-folder|folder"
	for _, id := range []string{"", "one", "two"} {
		r := ProfileProgressRepository{Store: s, Profile: id}
		if e = r.PutProgress("local", "", "track", 20000, 120000, "folder", 0, false); e != nil {
			t.Fatal(e)
		}
		if e = s.MarkListeningStatus(ProfileListeningKey(id, key), "completed"); e != nil {
			t.Fatal(e)
		}
	}
	rows, e := s.ListListeningContextsForProfile("one", 10)
	if e != nil || len(rows) != 1 {
		t.Fatal(rows, e)
	}
	if _, e = s.ResetListeningHistoryForProfile("one", "local", "folder"); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"", "one", "two"} {
		h, e := s.ListListeningHistoryForProfile(id)
		if e != nil || ((len(h) == 0) != (id == "one")) {
			t.Fatal(id, h, e)
		}
		m, e := s.ListeningOverridesForProfile(id)
		if e != nil || ((len(m) == 0) != (id == "one")) {
			t.Fatal(id, m, e)
		}
		r := ProfileProgressRepository{Store: s, Profile: id}
		if _, _, _, found, e := r.GetProgress("local", "", "track"); e != nil || !found {
			t.Fatal("resume lost", id, e)
		}
	}
}

func TestExplicitSharedAudibleProgressPreservesPrivatePositions(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	private := ProfileProgressRepository{Store: s, Profile: "child"}
	shared := ProfileProgressRepository{Store: s, Profile: "child", AudibleShared: true}
	box := ProfileProgressRepository{Store: s}
	other := ProfileProgressRepository{Store: s, Profile: "other"}
	if err = s.SetAudibleCloudPosition("book", 20000); err != nil {
		t.Fatal(err)
	}
	for i, r := range []ProfileProgressRepository{box, private, other} {
		if err = r.PutProgress("audible", "", "book", int64(20000+i*25000), 120000, "book", 0, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = private.PutProgress("local", "", "track", 30000, 120000, "folder", 0, false); err != nil {
		t.Fatal(err)
	}
	if private.AudibleCloudSync() || !shared.AudibleCloudSync() || shared.Account("local", "") != private.Account("local", "") {
		t.Fatal("incorrect provider policy")
	}
	pos, _, _, found, err := shared.GetProgress("audible", "", "book")
	if err != nil || !found || pos != 20000 {
		t.Fatalf("shared did not select account checkpoint: %d %v", pos, err)
	}
	if err = shared.PutProgress("audible", "", "book", 60000, 120000, "book", 0, false); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		repo ProfileProgressRepository
		want int64
	}{{private, 45000}, {other, 70000}, {box, 60000}} {
		pos, _, _, found, err = item.repo.GetProgress("audible", "", "book")
		if err != nil || !found || pos != item.want {
			t.Fatalf("profile %s checkpoint changed: %d %v", item.repo.Profile, pos, err)
		}
	}
	for _, sharedMode := range []bool{false, true} {
		want := int64(45000)
		if sharedMode {
			want = 60000
		}
		rows, err := s.ListRecentProgressWithPolicy("child", sharedMode, 10)
		if err != nil || len(rows) != 2 {
			t.Fatalf("resume rows: %+v %v", rows, err)
		}
		for _, row := range rows {
			if row.Provider == "audible" && row.PositionMS != want {
				t.Fatalf("wrong audible resume: %+v", row)
			}
		}
		history, err := s.ListListeningHistoryWithPolicy("child", sharedMode)
		if err != nil || len(history) != 2 {
			t.Fatalf("history rows: %+v %v", history, err)
		}
		for _, row := range history {
			if row.Provider == "audible" && row.PositionMS != want {
				t.Fatalf("wrong audible history: %+v", row)
			}
		}
	}
	pending, err := s.PendingAudiblePositions(10)
	if err != nil || len(pending) != 1 || pending[0].LocalMS != 60000 {
		t.Fatalf("private positions leaked or shared position missing: %+v %v", pending, err)
	}
	if _, err = s.ResetListeningHistoryForProfile("child", "", ""); err != nil {
		t.Fatal(err)
	}
	pos, _, _, found, err = box.GetProgress("audible", "", "book")
	if err != nil || !found || pos != 60000 {
		t.Fatal("private reset changed account position")
	}
}
