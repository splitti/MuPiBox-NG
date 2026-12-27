package timers

import (
	"testing"
	"time"
	_ "time/tzdata"
)

var berlin, _ = time.LoadLocation("Europe/Berlin")

func at(value string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", value, berlin)
	if err != nil {
		panic(err)
	}
	return t
}

// run steps through [from, to) every two seconds, stops every ring at once and
// returns the moments at which an alarm started.
func run(list []Alarm, from, to time.Time) (starts []time.Time) {
	state := AlarmState{}
	for now := from; now.Before(to); now = now.Add(2 * time.Second) {
		list, state = Step(list, state, now)
		if state.Ringing != "" {
			starts = append(starts, now)
			state = state.Stop()
		}
	}
	return starts
}

func alarm(clock string, days ...string) Alarm {
	return Alarm{ID: "a", Time: clock, Days: days, Enabled: true, ArmedAt: at("2026-01-01 00:00:00")}
}

func TestEveryOccurrenceRingsOnce(t *testing.T) {
	cases := map[string]struct {
		alarm    Alarm
		from, to string
		want     int
	}{
		"one time":             {alarm("07:00"), "2026-03-02 06:00:00", "2026-03-05 00:00:00", 1},
		"weekdays":             {alarm("07:00", "mon", "tue", "wed", "thu", "fri"), "2026-03-02 00:00:00", "2026-03-09 00:00:00", 5},
		"skipped hour":         {alarm("02:30", "sun"), "2026-03-29 00:00:00", "2026-03-29 12:00:00", 1},
		"repeated hour":        {alarm("02:30", "sun"), "2026-10-25 00:00:00", "2026-10-25 12:00:00", 1},
		"just before midnight": {alarm("23:59", "mon"), "2026-03-03 00:01:00", "2026-03-03 00:02:00", 1},
		"disabled":             {Alarm{ID: "a", Time: "07:00"}, "2026-03-02 06:00:00", "2026-03-02 08:00:00", 0},
		"too late":             {alarm("07:00"), "2026-03-02 07:05:00", "2026-03-02 09:00:00", 0},
		"caught up":            {alarm("07:00"), "2026-03-02 07:04:00", "2026-03-02 09:00:00", 1},
	}
	for name, c := range cases {
		if got := run([]Alarm{c.alarm}, at(c.from), at(c.to)); len(got) != c.want {
			t.Errorf("%s: rang %d times %v, want %d", name, len(got), got, c.want)
		}
	}
}

func TestNewAlarmDoesNotRingForThePast(t *testing.T) {
	a := alarm("07:00")
	a.ArmedAt = at("2026-03-02 07:02:00")
	if got := run([]Alarm{a}, at("2026-03-02 07:02:00"), at("2026-03-02 09:00:00")); len(got) != 0 {
		t.Fatalf("rang %v", got)
	}
	next, ok := a.Next(at("2026-03-02 07:02:00"))
	if !ok || !next.Equal(at("2026-03-03 07:00:00")) {
		t.Fatalf("next %v %v", next, ok)
	}
}

func TestNextFollowsWeekdays(t *testing.T) {
	next, ok := alarm("07:00", "mon").Next(at("2026-03-02 07:00:00")) // Monday, just rung
	if !ok || !next.Equal(at("2026-03-09 07:00:00")) {
		t.Fatalf("next %v %v", next, ok)
	}
}

func TestClockSetBackDoesNotRingAgain(t *testing.T) {
	list, state := Step([]Alarm{alarm("07:00", "mon")}, AlarmState{}, at("2026-03-02 07:00:00"))
	state = state.Stop()
	_, state = Step(list, state, at("2026-03-02 06:59:00"))
	_, state = Step(list, state, at("2026-03-02 07:00:00"))
	if state.Ringing != "" {
		t.Fatal("rang twice")
	}
}

func TestSnoozeRingLimitAndRestart(t *testing.T) {
	list := []Alarm{alarm("07:00")}
	list, state := Step(list, AlarmState{}, at("2026-03-02 07:00:00"))
	if state.Ringing != "a" || list[0].Enabled {
		t.Fatalf("ringing=%q enabled=%v", state.Ringing, list[0].Enabled)
	}
	// A used up one-time alarm keeps ringing and can still be snoozed.
	state = state.Snooze(at("2026-03-02 07:00:10"))
	_, state = Step(list, state, at("2026-03-02 07:05:00"))
	if state.Ringing != "" {
		t.Fatal("rang during the snooze")
	}
	_, state = Step(list, state, at("2026-03-02 07:05:10"))
	if state.Ringing != "a" {
		t.Fatal("did not ring after the snooze")
	}
	_, state = Step(list, state, at("2026-03-02 07:14:00"))
	if state.Ringing != "a" {
		t.Fatal("a restarted backend must continue to ring")
	}
	_, state = Step(list, state, at("2026-03-02 07:16:00"))
	if state.Ringing != "" || state.Snoozed != "" {
		t.Fatalf("did not end: %+v", state)
	}
}

func TestSnoozeSurvivesClockJumpBack(t *testing.T) {
	list, state := Step([]Alarm{alarm("07:00")}, AlarmState{}, at("2026-03-02 07:00:00"))
	state = state.Snooze(at("2026-03-02 07:00:00"))
	_, state = Step(list, state, at("2026-03-02 05:00:00"))
	_, state = Step(list, state, at("2026-03-02 05:05:00"))
	if state.Ringing != "a" {
		t.Fatalf("snooze stuck until %v", state.SnoozeUntil)
	}
}

func TestDeletedAlarmStopsRinging(t *testing.T) {
	_, state := Step([]Alarm{alarm("07:00")}, AlarmState{}, at("2026-03-02 07:00:00"))
	_, state = Step(nil, state, at("2026-03-02 07:00:02"))
	if state.Ringing != "" || len(state.Fired) != 0 {
		t.Fatalf("%+v", state)
	}
}

func TestValidateAlarms(t *testing.T) {
	good := []Alarm{alarm("07:00", "mon", "sun")}
	if err := ValidateAlarms(good); err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string][]Alarm{
		"time":      {alarm("7:00")},
		"hour":      {alarm("24:00")},
		"day":       {alarm("07:00", "monday")},
		"day twice": {alarm("07:00", "mon", "mon")},
		"id twice":  {good[0], good[0]},
		"too many":  make([]Alarm, AlarmLimit+1),
	} {
		if ValidateAlarms(list) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
