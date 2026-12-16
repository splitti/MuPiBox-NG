package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// fakeSystemctl replaces the state queries and privileged calls for one test
// and records every privileged call.
func fakeSystemctl(t *testing.T, fileState map[string]string, active map[string]bool) *[][]string {
	t.Helper()
	var calls [][]string
	restoreQuery, restorePrivileged := systemctlQuery, privilegedSystemctl
	systemctlQuery = func(_ context.Context, args ...string) string {
		switch args[0] {
		case "is-enabled":
			return fileState[args[1]]
		case "is-active":
			if active[args[1]] {
				return "active"
			}
			return "inactive"
		}
		t.Fatalf("unexpected query %v", args)
		return ""
	}
	privilegedSystemctl = func(_ context.Context, args ...string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { systemctlQuery, privilegedSystemctl = restoreQuery, restorePrivileged })
	return &calls
}

func TestEnableUnitsChangesOnlyWhatDiffers(t *testing.T) {
	units := []string{"smbd.service", "nmbd.service", "wsdd2.service"}
	for _, tc := range []struct {
		name   string
		state  map[string]string
		active map[string]bool
		want   [][]string
	}{
		{"boot with everything in place", map[string]string{"smbd.service": "enabled", "nmbd.service": "enabled", "wsdd2.service": "enabled"},
			map[string]bool{"smbd.service": true, "nmbd.service": true, "wsdd2.service": true}, nil},
		{"enabled but not running yet", map[string]string{"smbd.service": "enabled", "nmbd.service": "enabled", "wsdd2.service": "enabled"},
			map[string]bool{"smbd.service": true}, [][]string{{"start", "nmbd.service", "wsdd2.service"}}},
		{"masked and disabled", map[string]string{"smbd.service": "masked", "nmbd.service": "disabled", "wsdd2.service": "enabled"},
			map[string]bool{"wsdd2.service": true}, [][]string{{"unmask", "smbd.service"}, {"enable", "smbd.service", "nmbd.service"}, {"start", "smbd.service", "nmbd.service"}}},
		{"not installed still surfaces the enable error", map[string]string{"smbd.service": "enabled", "nmbd.service": "enabled", "wsdd2.service": ""},
			map[string]bool{"smbd.service": true, "nmbd.service": true}, [][]string{{"enable", "wsdd2.service"}, {"start", "wsdd2.service"}}},
	} {
		if got := enableUnitsCommands(units, tc.state, tc.active, true); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := enableUnitsCommands([]string{"mupibox-sendspin.service"}, map[string]string{"mupibox-sendspin.service": "static"}, nil, false); got != nil {
		t.Errorf("static unit without start: %v", got)
	}
}

func TestDisableUnitsChangesOnlyWhatDiffers(t *testing.T) {
	units := []string{"bluetooth.service", "wsdd2.service", "nmbd.service"}
	got := disableUnitsCommands(units,
		map[string]string{"bluetooth.service": "enabled", "wsdd2.service": "disabled", "nmbd.service": "not-found"},
		map[string]bool{"bluetooth.service": true, "wsdd2.service": true})
	want := [][]string{{"disable", "--now", "bluetooth.service"}, {"stop", "wsdd2.service"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	if got := disableUnitsCommands(units, map[string]string{"bluetooth.service": "disabled", "wsdd2.service": "masked"}, nil); got != nil {
		t.Fatalf("already disabled and stopped: %v", got)
	}
}

func TestBluetoothAlignmentOnBootDoesNotReloadSystemd(t *testing.T) {
	calls := fakeSystemctl(t, map[string]string{"bluetooth.service": "enabled"}, map[string]bool{"bluetooth.service": true})
	if err := setBluetoothService(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("enabled and running Bluetooth still ran %v", *calls)
	}
	calls = fakeSystemctl(t, map[string]string{"bluetooth.service": "masked"}, nil)
	if err := setBluetoothService(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"unmask", "bluetooth.service"}, {"enable", "bluetooth.service"}, {"start", "bluetooth.service"}}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("masked Bluetooth: %v, want %v", *calls, want)
	}
}

func TestUnitStatesReadsTheLastStdoutWord(t *testing.T) {
	restore := systemctlQuery
	t.Cleanup(func() { systemctlQuery = restore })
	systemctlQuery = func(_ context.Context, args ...string) string {
		return strings.Join(args, " ")
	}
	state, active := unitStates(context.Background(), []string{"x.service"})
	if state["x.service"] != "is-enabled x.service" || active["x.service"] {
		t.Fatalf("%v %v", state, active)
	}
}

func TestSpotifyPolicyControlsOnlyInstalledSpotifyServices(t *testing.T) {
	states := map[string]string{
		"mupibox-soloist-update.timer":         "enabled",
		"mupibox-spotify.service":              "enabled",
		"mupibox-soloist.service":              "enabled",
		"mupibox-soloist-update@auto.service":  "static",
		"mupibox-soloist-update@force.service": "static",
	}
	calls := fakeSystemctl(t, states, nil)
	if err := setSpotifyServices(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"disable", "--now", "mupibox-soloist-update.timer"},
		{"stop", "mupibox-soloist-update@auto.service", "mupibox-soloist-update@force.service"},
		{"disable", "--now", "mupibox-spotify.service", "mupibox-soloist.service"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("revocation ran %v, want %v", *calls, want)
	}
	states["mupibox-spotify.service"] = "not-found"
	states["mupibox-soloist.service"] = "disabled"
	states["mupibox-soloist-update.timer"] = "disabled"
	*calls = nil
	if err := setSpotifyServices(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	want = [][]string{
		{"enable", "mupibox-soloist-update.timer", "mupibox-soloist.service"},
		{"start", "mupibox-soloist-update.timer", "mupibox-soloist.service"},
		{"start", "--no-block", "mupibox-soloist-update@auto.service"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("activation ran %v, want %v", *calls, want)
	}
	states["mupibox-soloist.service"] = "masked"
	states["mupibox-soloist-update.timer"] = "not-found"
	*calls = nil
	if err := setSpotifyServices(context.Background(), true); err != nil || len(*calls) != 0 {
		t.Fatalf("missing/masked units: %v, error %v", *calls, err)
	}
}
