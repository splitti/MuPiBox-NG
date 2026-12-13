package store

import "testing"

func TestParentalRuntimeRoundTripAndTrim(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	want := ParentalRuntimeState{
		QuietNow:              true,
		QuietUntil:            "2026-10-04T21:00:00+02:00",
		DailyExtensionMinutes: map[string]int{"2026-10-04": 15},
		ListeningSeconds:      map[string]int64{"2026-10-03": 120, "2026-10-04": 3600},
	}
	if err := s.SaveParentalRuntime(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if !got.QuietNow || got.DailyExtensionMinutes["2026-10-04"] != 15 || got.ListeningSeconds["2026-10-04"] != 3600 {
		t.Fatalf("unexpected runtime: %#v", got)
	}
	got = TrimParentalRuntime(got, "2026-10-04")
	if _, ok := got.ListeningSeconds["2026-10-03"]; ok {
		t.Fatalf("old history day survived trim: %#v", got.ListeningSeconds)
	}
}
