package store

import (
	"testing"
	"time"
)

func TestProfileArchiveStoreRefusesExistingAndRollsBack(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	state := NormalizeParentalRuntime(ParentalRuntimeState{Profiles: map[string]ParentalProfile{"one": {Name: "One"}}})
	if err = s.SaveParentalRuntime(state); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreProfileData(state, "one", ProfileArchiveData{}, ChildLibraries{}); err == nil {
		t.Fatal("existing profile overwritten")
	}
	state.Profiles["orphan"] = ParentalProfile{Name: "Orphan"}
	if err = (ProfileProgressRepository{Store: s, Profile: "orphan"}).PutProgress("audible", "", "book", 1000, 2000, "book", 0, false); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreProfileData(state, "orphan", ProfileArchiveData{}, ChildLibraries{}); err == nil {
		t.Fatal("orphaned namespace overwritten")
	}
	actual, err := s.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := actual.Profiles["orphan"]; ok {
		t.Fatal("failed archive committed runtime")
	}
	d := ProfileArchiveData{Progress: []Progress{{Provider: "audible", MediaID: "book", PositionMS: 1000, DurationMS: 2000, UpdatedAt: time.Now()}, {Provider: "audible", MediaID: "book", PositionMS: 1000, DurationMS: 2000, UpdatedAt: time.Now()}}}
	if err = d.Validate(); err == nil {
		t.Fatal("duplicate records accepted")
	}
}
