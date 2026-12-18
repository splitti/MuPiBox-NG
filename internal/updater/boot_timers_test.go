package updater

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// A rollback that has to go on without its reboot starts the timers a boot
// would start: the enabled ones, after the services. A disabled or masked
// timer (is-enabled fails for both) stays off.
func TestSystemctlServicesStartsEnabledBootTimersAfterTheServices(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		fail    bool
		want    [][]string
	}{
		{name: "enabled", enabled: true, want: [][]string{{"is-enabled", "--quiet", "watch.timer"}, {"start", "watch.timer"}}},
		{name: "disabled or masked", want: [][]string{{"is-enabled", "--quiet", "watch.timer"}}},
		{name: "start fails", enabled: true, fail: true, want: [][]string{{"is-enabled", "--quiet", "watch.timer"}, {"start", "watch.timer"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls [][]string
			s := SystemctlServices{
				Units: []string{"mupibox-ng.service"}, OptionalUnits: []string{"mupibox-sendspin.service"}, BootTimers: []string{"watch.timer"},
				run: func(_ context.Context, args ...string) error {
					calls = append(calls, append([]string{}, args...))
					if args[0] == "is-enabled" && !tc.enabled || args[0] == "start" && args[1] == "watch.timer" && tc.fail {
						return errors.New("exit status 1")
					}
					return nil
				},
			}
			if err := s.Start(context.Background()); err != nil {
				t.Fatalf("a timer must never fail the start: %v", err)
			}
			want := append([][]string{{"start", "mupibox-ng.service"}, {"start", "mupibox-sendspin.service"}}, tc.want...)
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("calls=%v want=%v", calls, want)
			}
		})
	}
}

// The whole path: a boot rollback whose reboot requests all fail brings the
// enabled timer back with the services.
func TestBootRollbackWithoutRebootStartsTheBootTimers(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("original-db")); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}
	var starts []string
	services := &SystemctlServices{
		Units: []string{"mupibox-ng.service"}, OptionalUnits: []string{"mupibox-sendspin.service"}, BootTimers: []string{"mupibox-sendspin-watchdog.timer"},
		run: func(_ context.Context, args ...string) error {
			if args[0] == "start" {
				starts = append(starts, args[1:]...)
			}
			return nil
		},
	}
	if err := f.bootConfirm(services, fakeHealth{}, &fakeSystemManager{failReboot: true}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"mupibox-ng.service", "mupibox-sendspin.service", "mupibox-sendspin-watchdog.timer"}
	if !reflect.DeepEqual(starts, want) {
		t.Fatalf("starts=%v want=%v", starts, want)
	}
}
