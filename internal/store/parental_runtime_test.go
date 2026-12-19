package store

import (
	"encoding/json"
	"testing"
)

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

// An older version keeps fields it does not know. After a downgrade and a new
// upgrade, the action of a timer it replaced must not come back.
func TestSleepTimerActionBelongsToOneDeadline(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	timer := ParentalRuntimeState{
		SleepTimerEndsAt: "2026-12-19T20:00:00Z", SleepTimerBoundTo: "2026-12-19T20:00:00Z",
		SleepTimerAction: "poweroff", SleepTimerBootID: "boot-a", SleepTimerBootClockEndNs: 5,
		SleepTimerRelease: &SleepReleaseSettings{Mode: "manual"},
	}
	if err := s.SaveParentalRuntime(timer); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadParentalRuntime(); err != nil || got.SleepTimerAction != "poweroff" || got.SleepTimerBootClockEndNs != 5 {
		t.Fatalf("not stored: %+v %v", got, err)
	}
	doc := rawSetting(t, s, parentalRuntimeSettingKey)
	doc["sleep_timer_ends_at"] = "2026-12-20T20:00:00Z"
	raw, _ := json.Marshal(doc)
	if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key=?`, string(raw), parentalRuntimeSettingKey); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadParentalRuntime()
	if err != nil || got.SleepTimerEndsAt != "2026-12-20T20:00:00Z" {
		t.Fatalf("the newer timer is lost: %+v %v", got, err)
	}
	if got.SleepTimerAction != "" || got.SleepTimerBootID != "" || got.SleepTimerBootClockEndNs != 0 || got.SleepTimerRelease != nil {
		t.Fatalf("the action of the old timer stuck to the new one: %+v", got)
	}
}
