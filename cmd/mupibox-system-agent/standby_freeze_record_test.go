package main

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// frozenStandbyHost is a fake host in standby: wsdd2 and nmbd were frozen by
// standby, and Sendspin (running) is frozen by someone else.
func frozenStandbyHost(t *testing.T) *[]string {
	t.Helper()
	calls := fakeStandbyHost(t)
	standbyUnitActive = func(context.Context, string) bool { return true }
	fakeFrozen["mupibox-sendspin.service"] = true
	if err := setStandbyServices(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl freeze wsdd2.service", "systemctl freeze nmbd.service"}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("freeze calls %v, want %v", *calls, want)
	}
	*calls = nil
	return calls
}

func damageFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectNoFreezeRecord(t *testing.T) {
	t.Helper()
	for _, path := range []string{standbyFrozenUnitsFile, standbyFrozenUnitsCopy} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s must be gone: %v", path, err)
		}
	}
}

var damagedFreezeRecords = map[string]string{
	"empty":            "",
	"truncated":        `{"boot_id":"boot-1","units":["wsdd2.serv`,
	"not JSON":         "\x00\x00\x00\x00",
	"no boot ID":       `{"units":["wsdd2.service"]}`,
	"no units":         `{"boot_id":"boot-1"}`,
	"foreign unit":     `{"boot_id":"boot-1","units":["ssh.service"]}`,
	"unreleased array": `["wsdd2.service"]`,
}

// A damaged record proves nothing. With both copies damaged no unit is
// thawed, the error names what is still frozen, and it is reported once.
func TestDamagedFreezeRecordThawsNothing(t *testing.T) {
	ctx := context.Background()
	for name, content := range damagedFreezeRecords {
		t.Run(name, func(t *testing.T) {
			calls := frozenStandbyHost(t)
			damageFile(t, standbyFrozenUnitsFile, content)
			damageFile(t, standbyFrozenUnitsCopy, content)
			err := setStandbyServices(ctx, false)
			if len(*calls) != 0 {
				t.Fatalf("units thawed without proof of ownership: %v", *calls)
			}
			if !errors.Is(err, errStandbyRecordDamaged) || !strings.Contains(err.Error(), "wsdd2.service") || !strings.Contains(err.Error(), "mupibox-sendspin.service") {
				t.Fatalf("the error must name the units left frozen: %v", err)
			}
			expectNoFreezeRecord(t)
			if raw, err := os.ReadFile(standbyFrozenUnitsFile + ".damaged"); err != nil || string(raw) != content {
				t.Fatalf("damaged record not kept for diagnosis: %q %v", raw, err)
			}
			if err := setStandbyServices(ctx, false); err != nil || len(*calls) != 0 {
				t.Fatalf("second wake: err=%v calls=%v", err, *calls)
			}
		})
	}
}

// One damaged or missing copy is covered by the other one.
func TestFreezeRecordSurvivesTheLossOfOneCopy(t *testing.T) {
	ctx := context.Background()
	for name, path := range map[string]*string{"state directory": &standbyFrozenUnitsFile, "runtime directory": &standbyFrozenUnitsCopy} {
		for _, damage := range []string{"damaged", "missing"} {
			t.Run(name+" "+damage, func(t *testing.T) {
				calls := frozenStandbyHost(t)
				if damage == "missing" {
					if err := os.Remove(*path); err != nil {
						t.Fatal(err)
					}
				} else {
					damageFile(t, *path, "{broken")
				}
				if err := setStandbyServices(ctx, false); err != nil {
					t.Fatal(err)
				}
				if want := []string{"systemctl thaw wsdd2.service", "systemctl thaw nmbd.service"}; !reflect.DeepEqual(*calls, want) {
					t.Fatalf("thaw calls %v, want %v", *calls, want)
				}
				expectNoFreezeRecord(t)
			})
		}
	}
}

// A read error is not "no record": nothing is thawed or frozen, and the files
// stay for the next attempt.
func TestFreezeRecordReadErrorKeepsEverything(t *testing.T) {
	ctx := context.Background()
	calls := frozenStandbyHost(t)
	good := standbyFrozenUnitsFile
	standbyFrozenUnitsFile = t.TempDir() // reading a directory fails with EISDIR
	if err := os.Remove(standbyFrozenUnitsCopy); err != nil {
		t.Fatal(err)
	}
	for _, freeze := range []bool{false, true} {
		if err := setStandbyServices(ctx, freeze); err == nil || errors.Is(err, errStandbyRecordDamaged) {
			t.Fatalf("freeze=%v: want a plain read error, got %v", freeze, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("calls %v", *calls)
	}
	standbyFrozenUnitsFile = good
	if err := setStandbyServices(ctx, false); err != nil || len(*calls) != 2 {
		t.Fatalf("after the read error: err=%v calls=%v", err, *calls)
	}
}

// A reboot ends every freeze. A record left by an unclean shutdown must not
// claim a unit that someone else froze since.
func TestFreezeRecordOfAnEarlierBootIsIgnored(t *testing.T) {
	ctx := context.Background()
	calls := frozenStandbyHost(t)
	standbyBootID = func() (string, error) { return "boot-2", nil }
	fakeFrozen = map[string]bool{"wsdd2.service": true} // by someone else, after the reboot
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a stale record thawed a foreign freeze: %v", *calls)
	}
	expectNoFreezeRecord(t)

	// The same when the next standby begins before any wake.
	calls = frozenStandbyHost(t)
	standbyBootID = func() (string, error) { return "boot-2", nil }
	fakeFrozen = map[string]bool{"wsdd2.service": true}
	if err := setStandbyServices(ctx, true); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*calls, "systemctl thaw wsdd2.service") || !slices.Contains(*calls, "systemctl thaw nmbd.service") {
		t.Fatalf("thaw calls %v: only what this boot's standby froze", *calls)
	}
}

// Without a boot ID a record can be neither trusted nor written.
func TestFreezeWithoutBootIDChangesNothing(t *testing.T) {
	ctx := context.Background()
	calls := frozenStandbyHost(t)
	standbyBootID = func() (string, error) { return "", errors.New("no boot ID") }
	fakeFrozen = map[string]bool{"wsdd2.service": true}
	for _, freeze := range []bool{false, true} {
		if err := setStandbyServices(ctx, freeze); err == nil {
			t.Fatalf("freeze=%v: missing error", freeze)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("calls %v", *calls)
	}
}

// An unknown freezer state may be a foreign freeze: the unit is neither frozen
// nor claimed, the others are handled as usual.
func TestUnknownFreezerStateIsNotClaimed(t *testing.T) {
	ctx := context.Background()
	calls := fakeStandbyHost(t)
	standbyUnitActive = func(context.Context, string) bool { return true }
	query := standbyUnitFrozen
	standbyUnitFrozen = func(ctx context.Context, unit string) (bool, error) {
		if unit == "nmbd.service" {
			return false, errors.New("bus timeout")
		}
		return query(ctx, unit)
	}
	if err := setStandbyServices(ctx, true); err == nil || !strings.Contains(err.Error(), "nmbd.service left alone") {
		t.Fatalf("missing error for the unknown state: %v", err)
	}
	if slices.Contains(*calls, "systemctl freeze nmbd.service") || len(*calls) != 2 {
		t.Fatalf("freeze calls %v", *calls)
	}
	standbyUnitFrozen = query
	fakeFrozen["nmbd.service"] = true // it was frozen by someone else
	*calls = nil
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*calls, "systemctl thaw nmbd.service") || len(*calls) != 2 {
		t.Fatalf("thaw calls %v", *calls)
	}
}

// The state query fails on wake: the record proves the freeze is ours.
func TestWakeThawsRecordedUnitsWithUnknownState(t *testing.T) {
	calls := frozenStandbyHost(t)
	standbyUnitFrozen = func(context.Context, string) (bool, error) { return false, errors.New("bus timeout") }
	if err := setStandbyServices(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl thaw wsdd2.service", "systemctl thaw nmbd.service"}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("thaw calls %v, want %v", *calls, want)
	}
}

// failFor makes one systemctl command fail, optionally after it took effect.
func failFor(verb, unit string, takesEffect bool) {
	next := standbySystemctl
	standbySystemctl = func(ctx context.Context, args ...string) error {
		if args[0] == verb && slices.Contains(args, unit) {
			if takesEffect {
				_ = next(ctx, args...)
			}
			return errors.New(verb + " " + unit + " failed")
		}
		return next(ctx, args...)
	}
}

// A freeze that fails for one unit does not stop the others, and the unit is
// given up only if it is still running.
func TestPartlyFailedFreeze(t *testing.T) {
	ctx := context.Background()
	for _, takesEffect := range []bool{false, true} {
		calls := fakeStandbyHost(t)
		standbyUnitActive = func(context.Context, string) bool { return true }
		healthy := standbySystemctl
		failFor("freeze", "wsdd2.service", takesEffect)
		if err := setStandbyServices(ctx, true); err == nil {
			t.Fatal("missing error for the failed freeze")
		}
		if !fakeFrozen["nmbd.service"] || !fakeFrozen["mupibox-sendspin.service"] {
			t.Fatalf("the other units must still be frozen: %v", fakeFrozen)
		}
		standbySystemctl = healthy
		fakeFrozen["wsdd2.service"] = true // ours if the command took effect, otherwise someone else's
		*calls = nil
		if err := setStandbyServices(ctx, false); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(*calls, "systemctl thaw wsdd2.service"); got != takesEffect {
			t.Fatalf("takesEffect=%v: thaw calls %v", takesEffect, *calls)
		}
		expectNoFreezeRecord(t)
	}
}

// The agent dies between writing the record and the last freeze. The next
// wake thaws what was frozen and forgets the rest.
func TestInterruptedFreezeIsUndone(t *testing.T) {
	ctx := context.Background()
	calls := fakeStandbyHost(t)
	standbyUnitActive = func(context.Context, string) bool { return true }
	healthy := standbySystemctl
	standbySystemctl = func(ctx context.Context, args ...string) error {
		if slices.Contains(args, "wsdd2.service") {
			panic("agent killed")
		}
		return healthy(ctx, args...)
	}
	func() {
		defer func() { _ = recover() }()
		_ = setStandbyServices(ctx, true)
	}()
	standbySystemctl = healthy
	*calls = nil
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl thaw mupibox-sendspin.service"}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("thaw calls %v, want %v", *calls, want)
	}
	expectNoFreezeRecord(t)
}

// A failed thaw keeps only that unit on the record for the next attempt.
func TestPartlyFailedThawIsRetried(t *testing.T) {
	ctx := context.Background()
	calls := frozenStandbyHost(t)
	healthy := standbySystemctl
	failFor("thaw", "wsdd2.service", false)
	if err := setStandbyServices(ctx, false); err == nil {
		t.Fatal("missing error for the failed thaw")
	}
	if !fakeFrozen["wsdd2.service"] || fakeFrozen["nmbd.service"] {
		t.Fatalf("only wsdd2 may stay frozen: %v", fakeFrozen)
	}
	standbySystemctl = healthy
	fakeFrozen["nmbd.service"] = true // by someone else in the meantime
	*calls = nil
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl thaw wsdd2.service"}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("thaw calls %v, want %v", *calls, want)
	}
	expectNoFreezeRecord(t)
}

// A damaged record must not stop the next standby from working.
func TestDamagedFreezeRecordDoesNotBlockTheNextStandby(t *testing.T) {
	ctx := context.Background()
	calls := fakeStandbyHost(t)
	if err := setStandbyServices(ctx, true); err != nil {
		t.Fatal(err)
	}
	damageFile(t, standbyFrozenUnitsFile, "{broken")
	damageFile(t, standbyFrozenUnitsCopy, "{broken")
	fakeFrozen = map[string]bool{}
	*calls = nil
	if err := setStandbyServices(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := setStandbyServices(ctx, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl freeze wsdd2.service", "systemctl thaw wsdd2.service"}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("calls %v, want %v", *calls, want)
	}
}
