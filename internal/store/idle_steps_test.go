package store

import (
	"reflect"
	"strings"
	"testing"
)

func TestIdleStepsMigrateFromLegacySettings(t *testing.T) {
	v := BoxSettings{}
	v.Display.IdleTimeoutSeconds, v.Display.IdleAction = 300, "screensaver"
	v.Power.IdleShutdownMinutes = 60
	normalizeBoxSettings(&v)
	want := []IdleStep{{300, "screensaver"}}
	if !reflect.DeepEqual(v.Display.IdlePlaying, want) {
		t.Fatalf("playing = %#v", v.Display.IdlePlaying)
	}
	want = append(want, IdleStep{3300, "shutdown"})
	if !reflect.DeepEqual(v.Display.IdleStopped, want) || v.Power.IdleShutdownMinutes != 0 || !v.Display.IdleStepsConfigured {
		t.Fatalf("stopped = %#v, shutdown minutes %d", v.Display.IdleStopped, v.Power.IdleShutdownMinutes)
	}
	// A second normalization keeps the configured sequences.
	v.Display.IdleStopped = []IdleStep{{60, "off"}, {600, "standby"}}
	normalizeBoxSettings(&v)
	if len(v.Display.IdleStopped) != 2 || v.Display.IdleTimeoutSeconds != 60 || v.Display.IdleAction != "off" {
		t.Fatalf("after reconfiguration: %#v legacy %d/%s", v.Display.IdleStopped, v.Display.IdleTimeoutSeconds, v.Display.IdleAction)
	}
}

func TestIdleStepsMigrationWithoutDisplayIdle(t *testing.T) {
	v := BoxSettings{}
	v.Display.IdleAction = "none"
	v.Power.IdleShutdownMinutes = 30
	normalizeBoxSettings(&v)
	if len(v.Display.IdlePlaying) != 0 || !reflect.DeepEqual(v.Display.IdleStopped, []IdleStep{{1800, "shutdown"}}) {
		t.Fatalf("playing %#v stopped %#v", v.Display.IdlePlaying, v.Display.IdleStopped)
	}
}

func TestValidateIdleSteps(t *testing.T) {
	for _, tc := range []struct {
		steps     []IdleStep
		withPower bool
		err       string
	}{
		{[]IdleStep{{300, "screensaver"}, {300, "off"}, {3000, "standby"}, {3600, "shutdown"}}, true, ""},
		{[]IdleStep{{300, "screensaver"}, {900, "dim"}}, false, ""},
		{[]IdleStep{{300, "screensaver"}, {900, "dim"}, {300, "off"}}, false, ""},
		{[]IdleStep{{300, "dim"}, {900, "screensaver"}, {300, "off"}}, false, ""},
		{[]IdleStep{{300, "screensaver"}, {900, "dim"}, {300, "standby"}}, true, ""},
		{[]IdleStep{{300, "screensaver"}, {900, "dim"}, {300, "screensaver"}}, true, "cannot follow"},
		{[]IdleStep{{300, "dim"}, {900, "screensaver"}, {300, "dim"}}, true, "cannot follow"},
		{[]IdleStep{{300, "off"}, {900, "dim"}}, true, "cannot follow"},
		{[]IdleStep{{300, "screensaver"}, {300, "standby"}}, false, "must be dim, screensaver or off"},
		{[]IdleStep{{300, "off"}, {300, "screensaver"}}, true, "cannot follow"},
		{[]IdleStep{{5, "off"}}, true, "10..86400"},
		{[]IdleStep{{60, "sleep"}}, true, "must be dim"},
		{[]IdleStep{{10, "dim"}, {10, "screensaver"}, {10, "off"}, {10, "standby"}, {10, "shutdown"}, {10, "shutdown"}}, true, "at most"},
	} {
		err := validateIdleSteps("x", tc.steps, tc.withPower)
		if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%v: %v, want %q", tc.steps, err, tc.err)
		}
	}
}

func TestValidateStatusHiddenIcons(t *testing.T) {
	v := defaultBoxSettingsForTest()
	v.Display.StatusHidden = []string{"clock", "battery"}
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatalf("valid icons rejected: %v", err)
	}
	for _, bad := range [][]string{{"clock", "clock"}, {"weather"}} {
		v.Display.StatusHidden = bad
		if err := ValidateBoxSettings(v); err == nil || !strings.Contains(err.Error(), "status_hidden") {
			t.Fatalf("%v: %v", bad, err)
		}
	}
}

// TestClockFormatDefaultsAndValidation ensures old installs retain a 24-hour
// clock and the API rejects unsupported values instead of persisting them.
func TestClockFormatDefaultsAndValidation(t *testing.T) {
	v := NormalizeBoxSettings(defaultBoxSettingsForTest())
	if v.Display.ClockFormat != "24h" {
		t.Fatalf("default clock format = %q, want 24h", v.Display.ClockFormat)
	}
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatalf("default settings invalid: %v", err)
	}
	v.Display.ClockFormat = "12h"
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatalf("12-hour settings invalid: %v", err)
	}
	v.Display.ClockFormat = "arbitrary"
	if err := ValidateBoxSettings(v); err == nil || !strings.Contains(err.Error(), "clock_format") {
		t.Fatalf("expected invalid format to be rejected, got %v", err)
	}
}
