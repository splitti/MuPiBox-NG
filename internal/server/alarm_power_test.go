package server

import (
	"testing"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/timers"
)

func setAlarm(t *testing.T, box *sleepBox, in time.Duration) {
	t.Helper()
	box.alarms.location = func() *time.Location { return time.UTC }
	box.alarms.clockSynced = func() bool { return true }
	at := time.Now().UTC().Add(in)
	alarm := timers.Alarm{ID: "a", Time: at.Format("15:04"), Enabled: true}
	if in > 24*time.Hour {
		alarm.Days = []string{[]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}[at.Weekday()]}
	}
	if err := box.replaceAlarms([]timers.Alarm{alarm}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestAlarmWithinADayHoldsPower(t *testing.T) {
	for name, c := range map[string]struct {
		in   time.Duration
		want bool
	}{"soon": {time.Hour, true}, "tonight": {23 * time.Hour, true}, "in three days": {72 * time.Hour, false}} {
		box := newSleepBox(t, nil)
		setAlarm(t, box, c.in)
		if got := box.alarmHoldsPower(time.Now()); got != c.want {
			t.Errorf("%s: holds=%v", name, got)
		}
	}
	box := newSleepBox(t, nil)
	if box.alarmHoldsPower(time.Now()) {
		t.Error("no alarm, but power is held")
	}
}

// expire runs a sleep timer with power-off to its end on the test clock.
func expire(t *testing.T, box *sleepBox) {
	t.Helper()
	box.start(t, 1, sleepActionPoweroff)
	box.clock.pass(61 * time.Second)
	if got := box.step(); got != sleepActionPoweroff {
		t.Fatalf("test setup: action %q", got)
	}
}

func TestSleepTimerDoesNotSwitchOffBeforeAnAlarm(t *testing.T) {
	control := newSleepBox(t, nil)
	expire(t, control)
	if got := control.agent.count.Load(); got != 1 {
		t.Fatalf("control without an alarm: %d power-off requests", got)
	}
	box := newSleepBox(t, nil)
	setAlarm(t, box, time.Hour)
	expire(t, box)
	if got := box.agent.count.Load(); got != 0 {
		t.Fatalf("%d power-off requests", got)
	}
	if box.sleepPoweroffFiring.Load() {
		t.Fatal("still shown as switching off")
	}
}

func TestRingingBoxGoesNeitherToStandbyNorOff(t *testing.T) {
	idle := func(s *store.BoxSettings) {
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "standby"}, {AfterSeconds: 180, Action: "shutdown"}}
	}
	box := newSleepBox(t, idle)
	setAlarm(t, box, time.Hour)
	box.alarms.state.Ringing = "a"
	for _, action := range []string{"standby", "shutdown"} {
		if err := box.IdlePower(action); err != nil {
			t.Fatal(err)
		}
	}
	box.runSleepTimerAction(sleepActionStandby, box.sleepPoweroffGen)
	if box.StandbyActive() || box.agent.count.Load() != 0 {
		t.Fatalf("standby=%v power-offs=%d", box.StandbyActive(), box.agent.count.Load())
	}
}

func TestIdleDoesNotSwitchOffBeforeAnAlarm(t *testing.T) {
	idle := func(s *store.BoxSettings) {
		s.Display.IdleStopped = []store.IdleStep{{AfterSeconds: 180, Action: "shutdown"}}
	}
	box := newSleepBox(t, idle)
	setAlarm(t, box, time.Hour)
	if err := box.IdlePower("shutdown"); err != nil {
		t.Fatal(err)
	}
	if got := box.agent.count.Load(); got != 0 {
		t.Fatalf("%d power-off requests", got)
	}
	// Control: the same box without an alarm does switch off.
	control := newSleepBox(t, idle)
	if err := control.IdlePower("shutdown"); err != nil {
		t.Fatal(err)
	}
	if got := control.agent.count.Load(); got != 1 {
		t.Fatalf("control: %d power-off requests", got)
	}
}
