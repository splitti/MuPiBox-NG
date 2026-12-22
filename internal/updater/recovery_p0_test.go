package updater

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	stopRetryDelay = time.Millisecond
	backupReadRetryDelay = time.Millisecond
	// Plain text stands in for a database; see useRealDatabaseCheck.
	checkDatabase = func(_ context.Context, path string, _ ...string) error {
		_, err := os.Stat(path)
		return err
	}
	os.Exit(m.Run())
}

func readLastBootConfirm(t *testing.T, layout Layout) BootConfirmResult {
	t.Helper()
	raw, err := os.ReadFile(layout.lastBootConfirmPath())
	if err != nil {
		t.Fatal(err)
	}
	var result BootConfirmResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// crashAt models a power cut: the fake panics at the named point and the
// test continues from whatever the update left on disk.
type crashAt struct{}

func runUntilCrash(t *testing.T, install func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(crashAt); !ok {
				panic(r)
			}
		}
	}()
	install()
	t.Fatal("the simulated power cut did not happen")
}

// crashingServices cuts the power at the n-th Stop or Start call.
type crashingServices struct {
	*systemdLikeServices
	crashStop, crashStart int
}

func (c *crashingServices) Stop(ctx context.Context) error {
	if c.stops+1 == c.crashStop {
		c.stops++
		panic(crashAt{})
	}
	return c.systemdLikeServices.Stop(ctx)
}

func (c *crashingServices) Start(ctx context.Context) error {
	if c.starts+1 == c.crashStart {
		c.starts++
		panic(crashAt{})
	}
	return c.systemdLikeServices.Start(ctx)
}

// crashingHealth cuts the power at the n-th health check.
type crashingHealth struct {
	versionHealth
	calls, crashAt int
}

func (h *crashingHealth) Healthy(ctx context.Context) error {
	h.calls++
	if h.calls == h.crashAt {
		panic(crashAt{})
	}
	return h.versionHealth.Healthy(ctx)
}

// bootConfirmUntilClosed runs boot confirmation on successive boots until
// the cycle is closed (at most three boots), with a previous release that
// is healthy and a candidate that is not.
func bootConfirmUntilClosed(t *testing.T, engine *Engine, layout Layout) (boots int) {
	t.Helper()
	for boots = 1; boots <= 3; boots++ {
		bc := &BootConfirm{
			Layout: layout, Paths: engine.Paths, Services: &fakeServices{},
			Health: versionHealth{layout: layout, unhealthy: rollbackV2},
			System: &fakeSystemManager{}, Status: engine.Status, RebootRetryDelay: time.Millisecond,
			HealthTimeout: 50 * time.Millisecond, HealthRetryDelay: time.Millisecond, HealthSettleDelay: time.Millisecond,
		}
		if err := bc.Run(context.Background()); err != nil {
			t.Fatalf("boot %d: %v", boots, err)
		}
		marker, err := layout.ReadPendingMarker()
		if err != nil {
			t.Fatal(err)
		}
		if marker == nil {
			return boots
		}
		if marker.Phase == PhaseRecoveryFailed {
			t.Fatalf("boot %d ended in recovery_failed: %+v", boots, readLastBootConfirm(t, layout))
		}
	}
	t.Fatal("the cycle did not close within three boots")
	return boots
}

// P0.1: a power cut at every step of the live rollback. Whatever the update
// left behind, the following boots end with the previous release on the
// restored database and a closed cycle; the previous release never keeps
// the candidate's database.
func TestLiveRollbackPowerCutAtEveryStepRecoversOnBoot(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*crashingServices, *crashingHealth)
		// restoredByEngine: the cut came after the engine had restored and
		// recorded the backup; the previous release may have written since.
		restoredByEngine bool
	}{
		{name: "stopping the candidate", setup: func(s *crashingServices, _ *crashingHealth) { s.crashStop = s.stops + 2 }},
		{name: "starting the previous release", setup: func(s *crashingServices, _ *crashingHealth) { s.crashStart = s.starts + 2 }, restoredByEngine: true},
		{name: "health-checking the previous release", setup: func(_ *crashingServices, h *crashingHealth) { h.crashAt = 2 }, restoredByEngine: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine, layout, inner, _, v2 := newRollbackScenario(t)
			services := &crashingServices{systemdLikeServices: inner}
			health := &crashingHealth{versionHealth: versionHealth{layout: layout, unhealthy: rollbackV2}}
			engine.Services, engine.Health = services, health
			tc.setup(services, health)
			runUntilCrash(t, func() { _ = engine.Install(context.Background(), ChannelAlpha, v2) })

			marker, err := layout.ReadPendingMarker()
			if err != nil || marker == nil || marker.Phase != PhaseRollbackInProgress {
				t.Fatalf("the rollback intent must be durable before anything changes, marker=%+v err=%v", marker, err)
			}
			if tc.restoredByEngine {
				if marker.RestoredAt == "" {
					t.Fatalf("restore not recorded: %+v", marker)
				}
				// What the previous release writes after the restore stays.
				if err := os.WriteFile(engine.Paths.Database, []byte("previous-wrote"), 0640); err != nil {
					t.Fatal(err)
				}
			}
			bootConfirmUntilClosed(t, engine, layout)
			if current, _ := layout.CurrentVersion(); current != rollbackV1 {
				t.Fatalf("current=%q want %q", current, rollbackV1)
			}
			want := "original-db"
			if tc.restoredByEngine {
				want = "previous-wrote"
			}
			if db := readDB(t, engine); db != want {
				t.Fatalf("database=%q want %q", db, want)
			}
		})
	}
}

// The same for steps without a call to cut at: the state a power cut leaves
// between activating the previous release and finishing the restore.
func TestLiveRollbackPowerCutBetweenActivateAndRestoreRecoversOnBoot(t *testing.T) {
	for _, sidecar := range []bool{false, true} {
		engine, layout, _, _, v2 := newRollbackScenario(t)
		engine.Health = fakeHealth{fail: true}
		// Run to the hand-over, then rewind to "activated, not restored".
		services := engine.Services.(*systemdLikeServices)
		services.failStartAt = services.starts + 2
		_ = engine.Install(context.Background(), ChannelAlpha, v2)
		marker, _ := layout.ReadPendingMarker()
		if marker == nil {
			t.Fatal("marker missing")
		}
		m := *marker
		m.RestoredAt = ""
		if err := layout.writePendingMarker(m); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(engine.Paths.Database, []byte("candidate-db"), 0640); err != nil {
			t.Fatal(err)
		}
		if sidecar { // a restore cut off after the database, before its sidecars
			if err := os.WriteFile(engine.Paths.Database+"-wal", []byte("candidate-wal"), 0640); err != nil {
				t.Fatal(err)
			}
		}
		bootConfirmUntilClosed(t, engine, layout)
		if db := readDB(t, engine); db != "original-db" {
			t.Fatalf("sidecar=%v: database=%q", sidecar, db)
		}
		if _, err := os.Stat(engine.Paths.Database + "-wal"); !os.IsNotExist(err) {
			t.Fatalf("sidecar=%v: a candidate WAL must not survive the restore (%v)", sidecar, err)
		}
	}
}

// P0.1 across releases: the live update runs the previous release's
// updater, which (before this fix) kept the marker in
// awaiting_boot_confirmation while it re-activated the previous release. A
// power cut there leaves the previous release active on the candidate's
// database. The boot confirmation installed from the candidate must not
// just close the cycle when the previous release does not work with it.
func TestBootConfirmAwaitingWithPreviousActiveRestoresWhenUnhealthy(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.1.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("original-db")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.paths.Database, []byte("candidate-db-schema-30"), 0640); err != nil {
		t.Fatal(err)
	}
	services := &fakeServices{}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, fakeHealth{fail: true}, system)
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if db, _ := os.ReadFile(f.paths.Database); string(db) != "original-db" {
		t.Fatalf("database=%q, the backup must be restored", db)
	}
	if services.stopCalls == 0 {
		t.Fatal("the services must be stopped before the restore")
	}
	marker, _ := f.layout.ReadPendingMarker()
	if marker == nil || marker.RestoredAt == "" || system.rebootCalls != 1 {
		t.Fatalf("restored rollback must stay open across its reboot: %+v reboots=%d", marker, system.rebootCalls)
	}
}

// P0.2: a failed stop is retried a bounded number of times; a transient
// failure does not hand the rollback over.
func TestEngineLiveRollbackRetriesTransientStopFailure(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = versionHealth{layout: layout, unhealthy: rollbackV2}
	services.failStopAt = services.stops + 2
	if err := engine.Install(context.Background(), ChannelAlpha, v2); err == nil {
		t.Fatal("expected the failed candidate to return an error")
	}
	if marker, _ := layout.ReadPendingMarker(); marker != nil || system.rebootCalls != 0 {
		t.Fatalf("a rollback that stops on the second try completes live: marker=%+v reboots=%d", marker, system.rebootCalls)
	}
	if db := readDB(t, engine); db != "original-db" {
		t.Fatalf("database=%q", db)
	}
}

// P0.2 on boot: the backup is never restored while a service may still run.
// Every attempt that cannot stop them reboots for the next one, and the
// attempt budget ends the loop in recovery_failed with the services started.
func TestBootRollbackStopFailureNeverRestoresAndIsBounded(t *testing.T) {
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
	if err := os.WriteFile(f.paths.Database, []byte("candidate-db"), 0640); err != nil {
		t.Fatal(err)
	}
	reboots := 0
	for boot := 1; boot <= maxRollbackBootAttempts+1; boot++ {
		services := &fakeServices{failStop: true}
		system := &fakeSystemManager{}
		bc := f.bootConfirm(services, fakeHealth{}, system)
		_ = bc.Run(context.Background())
		reboots += system.rebootCalls
		if db, _ := os.ReadFile(f.paths.Database); string(db) != "candidate-db" {
			t.Fatalf("boot %d restored under running services: %q", boot, db)
		}
		if boot == maxRollbackBootAttempts && services.startCalls == 0 {
			t.Fatal("the last attempt must start the services again")
		}
	}
	if reboots != maxRollbackBootAttempts-1 {
		t.Fatalf("reboots=%d, want %d (bounded by the attempt budget)", reboots, maxRollbackBootAttempts-1)
	}
	if m, _ := f.layout.ReadPendingMarker(); m == nil || m.Phase != PhaseRecoveryFailed {
		t.Fatalf("expected recovery_failed after the budget, got %+v", m)
	}
	if current, _ := f.layout.CurrentVersion(); current != "0.2.0" {
		t.Fatalf("nothing may be swapped while the services cannot be stopped, current=%q", current)
	}
}

// P0.4: a missing or truncated backup. Nothing is stopped or swapped, the
// cycle ends in recovery_failed without a reboot.
func TestBootRollbackWithUnusableBackupChangesNothing(t *testing.T) {
	for name, damage := range map[string]func(dir string){
		"missing":   func(dir string) { os.RemoveAll(dir) },
		"truncated": func(dir string) { os.Truncate(filepath.Join(dir, "mupibox.db"), 2) },
		"manifest":  func(dir string) { os.WriteFile(filepath.Join(dir, backupManifestName), []byte("{"), 0640) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newBootconfirmFixture(t)
			f.makeRelease("0.1.0", nil, true)
			f.makeRelease("0.2.0", nil, true)
			f.activate("0.2.0")
			backup := f.makeBackup("original-db")
			writeManifestFor(t, backup)
			damage(backup)
			if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backup); err != nil {
				t.Fatal(err)
			}
			marker, _ := f.layout.ReadPendingMarker()
			if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
				t.Fatal(err)
			}
			services, system := &fakeServices{}, &fakeSystemManager{}
			if err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background()); err != nil {
				t.Fatal(err)
			}
			if services.stopCalls != 0 || system.rebootCalls != 0 {
				t.Fatalf("stops=%d reboots=%d, want none", services.stopCalls, system.rebootCalls)
			}
			if current, _ := f.layout.CurrentVersion(); current != "0.2.0" {
				t.Fatalf("current=%q", current)
			}
			if m, _ := f.layout.ReadPendingMarker(); m == nil || m.Phase != PhaseRecoveryFailed {
				t.Fatalf("marker=%+v", m)
			}
			if r := readLastBootConfirm(t, f.layout); r.Result != "recovery_failed" || !strings.Contains(r.Reason, "impossible") {
				t.Fatalf("result=%+v", r)
			}
		})
	}
}

// P0.4: a full card. Nothing changes and no reboot is requested (it would
// not free space); the attempt counts against the budget.
func TestBootRollbackWithFullCardWaitsWithoutChanges(t *testing.T) {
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
	saved := fsUsage
	fsUsage = func(string) (uint64, uint64, error) { return 1 << 20, 1, nil }
	defer func() { fsUsage = saved }()
	services, system := &fakeServices{}, &fakeSystemManager{}
	err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background())
	if !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("expected ErrInsufficientStorage, got %v", err)
	}
	if services.stopCalls != 0 || system.rebootCalls != 0 {
		t.Fatalf("stops=%d reboots=%d, want none", services.stopCalls, system.rebootCalls)
	}
	m, _ := f.layout.ReadPendingMarker()
	if m == nil || m.Phase != PhaseRollbackInProgress || m.BootAttempts != 1 {
		t.Fatalf("marker=%+v", m)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "rollback_waiting" {
		t.Fatalf("result=%+v", r)
	}
}

// P0.4: an unreadable marker is left alone: no change, no reboot.
func TestBootConfirmCorruptMarkerChangesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	if err := os.MkdirAll(f.layout.StateDir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.layout.pendingMarkerPath(), []byte("{\"schema\":1,"), 0640); err != nil {
		t.Fatal(err)
	}
	services, system := &fakeServices{}, &fakeSystemManager{}
	if err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background()); err == nil {
		t.Fatal("expected an error for an unreadable marker")
	}
	if services.stopCalls != 0 || system.rebootCalls != 0 {
		t.Fatalf("stops=%d reboots=%d", services.stopCalls, system.rebootCalls)
	}
	if _, err := os.Stat(f.layout.pendingMarkerPath()); err != nil {
		t.Fatalf("the marker must stay for diagnosis: %v", err)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "marker_unreadable" {
		t.Fatalf("result=%+v", r)
	}
}

// P0.1: if the rollback intent cannot be recorded, the live rollback changes
// nothing and leaves the decision to boot confirmation after a reboot.
func TestEngineLiveRollbackMarkerWriteFailureChangesNothing(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = versionHealth{layout: layout, unhealthy: rollbackV2}
	saved := writeMarkerFile
	defer func() { writeMarkerFile = saved }()
	services.onStart = func(current string) {
		if current == rollbackV2 {
			os.WriteFile(services.database, []byte("candidate-db"), 0640)
			writeMarkerFile = func(string, []byte, os.FileMode) error { return errors.New("no space left on device") }
		}
	}
	stops := services.stops
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	if err == nil || !strings.Contains(err.Error(), "not started") {
		t.Fatalf("expected a not-started rollback, got %v", err)
	}
	writeMarkerFile = saved
	if services.stops != stops+1 {
		t.Fatalf("nothing may be stopped without a durable intent, stops=%d", services.stops-stops)
	}
	if current, _ := layout.CurrentVersion(); current != rollbackV2 {
		t.Fatalf("current=%q", current)
	}
	marker, _ := layout.ReadPendingMarker()
	if marker == nil || marker.Phase != PhaseAwaitingBootConfirmation {
		t.Fatalf("the awaiting marker must stay for boot confirmation: %+v", marker)
	}
	if system.rebootCalls != 1 {
		t.Fatalf("expected the recovery reboot, got %d", system.rebootCalls)
	}
}

// startIssueServices reports what the last Start left out, like
// SystemctlServices.
type startIssueServices struct {
	*systemdLikeServices
	issues []string
}

func (s *startIssueServices) StartIssues() []string { return s.issues }

// P0.3: the previous release is healthy but a listener did not come back
// (for example port 80 is taken). The rollback is complete and closed --
// no rollback loop -- and the limitation is visible in the status.
func TestEngineLiveRollbackDegradedIsClosedAndVisible(t *testing.T) {
	engine, layout, inner, system, v2 := newRollbackScenario(t)
	engine.Health = versionHealth{layout: layout, unhealthy: rollbackV2}
	engine.Services = &startIssueServices{systemdLikeServices: inner, issues: []string{"listener mupibox-web-port80.socket not restored"}}
	if err := engine.Install(context.Background(), ChannelAlpha, v2); err == nil {
		t.Fatal("expected an error for the failed candidate")
	}
	if marker, _ := layout.ReadPendingMarker(); marker != nil || system.rebootCalls != 0 {
		t.Fatalf("degraded rollback must close without reboot: marker=%+v reboots=%d", marker, system.rebootCalls)
	}
	status, _ := engine.Status.Read()
	if status.Message != "rolled back to "+rollbackV1 || !strings.Contains(status.Error, "port80") {
		t.Fatalf("status must report the rollback and show the limitation: %+v", status)
	}
}

// P0.3: a previous release that does not answer after the restore is not a
// completed rollback. The verified restore is kept (RestoredAt), the next
// boot does not restore again and closes the cycle with a visible result.
func TestEngineLiveRollbackUnhealthyPreviousIsVerifiedAfterReboot(t *testing.T) {
	engine, layout, _, system, v2 := newRollbackScenario(t)
	engine.Health = fakeHealth{fail: true}
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	expectRollbackHandedOver(t, engine, layout, system, err)
	marker, _ := layout.ReadPendingMarker()
	if marker.RestoredAt == "" {
		t.Fatalf("verified restore not recorded: %+v", marker)
	}
	if err := os.WriteFile(engine.Paths.Database, []byte("previous-wrote"), 0640); err != nil {
		t.Fatal(err)
	}
	services, bootSystem := &fakeServices{}, &fakeSystemManager{}
	bc := &BootConfirm{
		Layout: layout, Paths: engine.Paths, Services: services, Health: fakeHealth{fail: true},
		System: bootSystem, Status: engine.Status, RebootRetryDelay: time.Millisecond,
		HealthTimeout: 20 * time.Millisecond, HealthRetryDelay: time.Millisecond, HealthSettleDelay: time.Millisecond,
	}
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if db := readDB(t, engine); db != "previous-wrote" {
		t.Fatalf("a restored rollback must not be restored again: %q", db)
	}
	if services.stopCalls != 0 || bootSystem.rebootCalls != 0 {
		t.Fatalf("closing must not stop or reboot: stops=%d reboots=%d", services.stopCalls, bootSystem.rebootCalls)
	}
	if m, _ := layout.ReadPendingMarker(); m != nil {
		t.Fatalf("cycle must close: %+v", m)
	}
	if r := readLastBootConfirm(t, layout); r.Result != "rolled_back_unhealthy" {
		t.Fatalf("result=%+v", r)
	}
	status, _ := engine.Status.Read()
	if !strings.Contains(status.Message, "not healthy") {
		t.Fatalf("status=%+v", status)
	}
}

// P0.4: the reboot request fails on every try. The services come back live
// and the restored rollback closes, so updates are not blocked until
// someone restarts the box.
func TestBootRollbackFailedRebootStartsServicesAndCloses(t *testing.T) {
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
	services := &fakeServices{}
	system := &fakeSystemManager{failReboot: true}
	if err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if services.startCalls == 0 {
		t.Fatal("services must be started when the reboot fails")
	}
	if m, _ := f.layout.ReadPendingMarker(); m != nil {
		t.Fatalf("marker=%+v", m)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "rolled_back" || !strings.HasPrefix(r.RebootStatus, "failed_after_retries") {
		t.Fatalf("result=%+v", r)
	}
}

// P0.5: the recovery reboot runs on its own bounded context even when the
// run context is already used up.
func TestBootRollbackRetryRebootUsesFreshBoundedContext(t *testing.T) {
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
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	system := &contextSystem{fakeSystemManager: &fakeSystemManager{}}
	err := f.bootConfirm(&fakeServices{}, fakeHealth{}, system).Run(ctx)
	if err == nil {
		t.Fatal("a rollback with an expired run context must not report success")
	}
	if system.rebootCalls != 1 || system.rebootErr != nil {
		t.Fatalf("reboot calls=%d err=%v, want one on a live, bounded context", system.rebootCalls, system.rebootErr)
	}
	if !system.rebootHadDeadline {
		t.Fatal("the recovery reboot request must be bounded")
	}
}

// contextSystem honors its contexts like systemctl does.
type contextSystem struct {
	*fakeSystemManager
	rebootErr         error
	rebootHadDeadline bool
}

func (c *contextSystem) DaemonReload(ctx context.Context) error {
	c.daemonReloadCalls++
	return ctx.Err()
}

func (c *contextSystem) Reboot(ctx context.Context) error {
	c.rebootCalls++
	_, c.rebootHadDeadline = ctx.Deadline()
	c.rebootErr = ctx.Err()
	return c.rebootErr
}

// Backups carry a manifest, and CheckRestorable accepts them; backups of
// earlier releases (no manifest) are checked for a non-empty database.
func TestCheckRestorableManifestAndLegacyBackups(t *testing.T) {
	root := t.TempDir()
	paths := PersistentPaths{Database: filepath.Join(root, "data", "mupibox.db"), SystemConfig: filepath.Join(root, "config.json")}
	os.MkdirAll(filepath.Dir(paths.Database), 0755)
	os.WriteFile(paths.Database, []byte("live-db"), 0640)
	os.WriteFile(paths.Database+"-wal", []byte("wal"), 0640)
	os.WriteFile(paths.SystemConfig, []byte("{}"), 0640)
	dir, err := Backup(paths, filepath.Join(root, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, backupManifestName)); err != nil {
		t.Fatalf("backup has no manifest: %v", err)
	}
	if _, err := CheckRestorable(context.Background(), paths, dir); err != nil {
		t.Fatalf("complete backup refused: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "mupibox.db-wal"), []byte("w"), 0640)
	if _, err := CheckRestorable(context.Background(), paths, dir); !errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("size mismatch not detected: %v", err)
	}
	legacy := filepath.Join(root, "legacy")
	os.MkdirAll(legacy, 0755)
	if _, err := CheckRestorable(context.Background(), paths, legacy); !errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("legacy backup without database accepted: %v", err)
	}
	os.WriteFile(filepath.Join(legacy, "mupibox.db"), []byte("db"), 0640)
	if _, err := CheckRestorable(context.Background(), paths, legacy); err != nil {
		t.Fatalf("legacy backup refused: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "mupibox.db-wal"), []byte("wal"), 0640) // matches the manifest again
	if err := Restore(paths, dir); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRestored(paths, dir); err != nil {
		t.Fatalf("restored state must match the backup: %v", err)
	}
	os.WriteFile(paths.Database+"-wal", []byte("other"), 0640)
	if err := VerifyRestored(paths, dir); err == nil {
		t.Fatal("a WAL that differs from the backup must fail verification")
	}
	os.WriteFile(paths.Database+"-wal", []byte("wal"), 0640)
	os.WriteFile(paths.Database+"-shm", []byte("stale"), 0640)
	if err := VerifyRestored(paths, dir); err == nil {
		t.Fatal("a sidecar the backup does not have must fail verification")
	}
}

// sameFileContent compares in chunks, including files larger than a chunk.
func TestSameFileContentDetectsLateDifferences(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	data := make([]byte, 200<<10)
	os.WriteFile(a, data, 0640)
	os.WriteFile(b, data, 0640)
	if err := sameFileContent(a, b); err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] = 1
	os.WriteFile(b, data, 0640)
	if err := sameFileContent(a, b); err == nil {
		t.Fatal("difference in the last chunk not detected")
	}
	os.WriteFile(b, data[:len(data)-1], 0640)
	if err := sameFileContent(a, b); err == nil {
		t.Fatal("shorter file not detected")
	}
	if err := sameFileContent(filepath.Join(dir, "x"), filepath.Join(dir, "y")); err != nil {
		t.Fatalf("both missing must be equal: %v", err)
	}
	if err := sameFileContent(filepath.Join(dir, "x"), a); err == nil {
		t.Fatal("extra live file must differ")
	}
}

// A restore that reports success but leaves other data behind (an I/O
// error the copy did not see, a writer that was not stopped) is not
// recorded as restored: the attempt reboots and the next boot restores
// again; only then does the cycle move on.
func TestBootRollbackUnverifiedRestoreIsRepeated(t *testing.T) {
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
	saved := restoreBackup
	defer func() { restoreBackup = saved }()
	restoreBackup = func(paths PersistentPaths, dir string) error {
		if err := saved(paths, dir); err != nil {
			return err
		}
		return os.WriteFile(paths.Database, []byte("written-behind-the-restore"), 0640)
	}
	system := &fakeSystemManager{}
	if err := f.bootConfirm(&fakeServices{}, fakeHealth{}, system).Run(context.Background()); err == nil {
		t.Fatal("an unverified restore must not report success")
	}
	m, _ := f.layout.ReadPendingMarker()
	if m == nil || m.RestoredAt != "" || system.rebootCalls != 1 {
		t.Fatalf("unverified restore recorded or no retry reboot: %+v reboots=%d", m, system.rebootCalls)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "rollback_retry_scheduled" || !strings.Contains(r.Reason, "verify") {
		t.Fatalf("result=%+v", r)
	}
	restoreBackup = saved
	if err := f.bootConfirm(&fakeServices{}, fakeHealth{}, &fakeSystemManager{}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if db, _ := os.ReadFile(f.paths.Database); string(db) != "original-db" {
		t.Fatalf("database=%q", db)
	}
	f.expectRestoredAndClose(t)
}
