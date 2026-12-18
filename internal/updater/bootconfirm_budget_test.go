package updater

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// bootConfirmRunTimeout is the run budget the shipped unit leaves for the
// boot-confirm run: TimeoutStartSec minus the shutdown reserve.
func bootConfirmRunTimeout(t *testing.T) time.Duration {
	t.Helper()
	return bootConfirmUnitTimeout(t) - BootConfirmShutdownReserve
}

// bootConfirmUnitTimeout reads TimeoutStartSec from the shipped unit.
func bootConfirmUnitTimeout(t *testing.T) time.Duration {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", recoveryUnitName))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "TimeoutStartSec="); ok {
			seconds, err := strconv.Atoi(value)
			if err != nil {
				t.Fatalf("TimeoutStartSec=%q: %v", value, err)
			}
			return time.Duration(seconds) * time.Second
		}
	}
	t.Fatalf("%s has no TimeoutStartSec", recoveryUnitName)
	return 0
}

// A candidate that never becomes healthy (the usual failed update) uses the
// whole health budget plus at most one retry pause. With the default
// budgets the rollback must still fit into the same run; otherwise every
// such update needs one extra reboot before it rolls back.
func TestBootConfirmDefaultBudgetsLeaveRoomForSameRunRollback(t *testing.T) {
	var defaults BootConfirm
	defaults.defaults()
	run := bootConfirmRunTimeout(t)
	health := defaults.HealthTimeout + defaults.HealthRetryDelay
	if left := run - health; left < defaults.RollbackMinBudget {
		t.Fatalf("a %s run leaves %s after a %s health evaluation, below the %s rollback minimum: "+
			"every never-healthy candidate needs an extra reboot before its rollback", run, left, health, defaults.RollbackMinBudget)
	}
}

// stopTimer notes how much of the run was left when the rollback stopped
// the services.
type stopTimer struct {
	ServiceController
	deadline time.Time
	left     time.Duration
	stopped  bool
}

func (s *stopTimer) Stop(ctx context.Context) error {
	if !s.stopped {
		s.left, s.stopped = time.Until(s.deadline), true
	}
	return s.ServiceController.Stop(ctx)
}

// The same budgets in a real run, scaled 1:50: the second failed boot of a
// never-healthy candidate rolls back in that run instead of scheduling the
// rollback for one more boot.
func TestBootConfirmDefaultBudgetsRollBackNeverHealthyCandidateInSameRun(t *testing.T) {
	const scale = 50
	var defaults BootConfirm
	defaults.defaults()
	run := bootConfirmRunTimeout(t) / scale

	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("restored-db")); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.IncrementBootAttempts(*marker); err != nil { // the first failed boot
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), run)
	defer cancel()
	deadline, _ := ctx.Deadline()
	services := &stopTimer{ServiceController: &fakeServices{}, deadline: deadline}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, fakeHealth{fail: true}, system)
	bc.HealthTimeout = defaults.HealthTimeout / scale
	bc.HealthRetryDelay = defaults.HealthRetryDelay / scale
	bc.HealthSettleDelay = defaults.HealthSettleDelay / scale
	bc.RollbackMinBudget = defaults.RollbackMinBudget / scale
	if err := bc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if current, _ := f.layout.CurrentVersion(); current != "0.1.0" {
		raw, _ := os.ReadFile(filepath.Join(f.layout.StateDir(), "last-boot-confirm.json"))
		t.Fatalf("no rollback in this run (current=%q, %d reboots): %s", current, system.rebootCalls, raw)
	}
	if db, _ := os.ReadFile(f.paths.Database); string(db) != "restored-db" {
		t.Fatalf("database not restored: %q", db)
	}
	t.Logf("rollback started with %s of the %s run left (minimum %s), real time x%d: %s of %s",
		services.left.Round(time.Millisecond), run, bc.RollbackMinBudget, scale,
		(services.left * scale).Round(time.Second), run*scale)
}
