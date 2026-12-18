package updater

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// bootconfirmFixture is the shared setup for every test in this file: a
// Layout rooted in a temp directory with a fake SystemdUnitDir (never the
// real /etc/systemd/system), plus helpers to create release directories
// with configurable deploy/ contents and pre-update backups.
type bootconfirmFixture struct {
	t      *testing.T
	root   string
	layout Layout
	paths  PersistentPaths
}

func newBootconfirmFixture(t *testing.T) *bootconfirmFixture {
	t.Helper()
	root := t.TempDir()
	layout := Layout{Root: filepath.Join(root, "release"), SystemdUnitDir: filepath.Join(root, "systemd-units")}
	if err := layout.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(layout.SystemdUnitDir, 0755); err != nil {
		t.Fatal(err)
	}
	paths := PersistentPaths{Database: filepath.Join(root, "state", "mupibox.db")}
	if err := os.MkdirAll(filepath.Dir(paths.Database), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Database, []byte("live-db-content"), 0644); err != nil {
		t.Fatal(err)
	}
	return &bootconfirmFixture{t: t, root: root, layout: layout, paths: paths}
}

// makeRelease creates <Root>/releases/<version>/ with a minimal payload
// plus the given deploy/ files (name -> content). includeBootstrap
// controls whether this release ships the INST-001 recovery bootstrap at
// all -- false simulates a release that predates the mechanism entirely.
func (f *bootconfirmFixture) makeRelease(version string, deployFiles map[string]string, includeBootstrap bool) string {
	f.t.Helper()
	dir, err := f.layout.ReleaseDir(version)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "deploy"), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte(version), 0644); err != nil {
		f.t.Fatal(err)
	}
	if includeBootstrap {
		if err := os.WriteFile(filepath.Join(dir, "bin", "mupibox-boot-confirm"), []byte("boot-confirm-"+version), 0755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "deploy", recoveryUnitName), []byte("[Unit]\nDescription=boot-confirm "+version+"\n"), 0644); err != nil {
			f.t.Fatal(err)
		}
	}
	for name, content := range deployFiles {
		if err := os.WriteFile(filepath.Join(dir, "deploy", name), []byte(content), 0644); err != nil {
			f.t.Fatal(err)
		}
	}
	return dir
}

func (f *bootconfirmFixture) activate(version string) {
	f.t.Helper()
	if _, err := f.layout.Activate(version); err != nil {
		f.t.Fatal(err)
	}
}

// makeBackup creates a pre-update backup directory containing exactly
// the mupibox.db content Backup()/Restore() expect.
func (f *bootconfirmFixture) makeBackup(dbContent string) string {
	f.t.Helper()
	dir := filepath.Join(f.root, "backups", "pre-update-test")
	if err := os.MkdirAll(dir, 0750); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mupibox.db"), []byte(dbContent), 0644); err != nil {
		f.t.Fatal(err)
	}
	return dir
}

func (f *bootconfirmFixture) bootConfirm(services ServiceController, health HealthChecker, system SystemManager) *BootConfirm {
	return &BootConfirm{
		Layout: f.layout, Paths: f.paths, Services: services, Health: health, System: system,
		Status:        NewStatusStore(filepath.Join(f.root, "updates", "status.json")),
		HealthTimeout: 200 * time.Millisecond, HealthRetryDelay: time.Millisecond, HealthSettleDelay: time.Millisecond,
		RebootRetryDelay: time.Millisecond,
	}
}

// expectRestoredAndClose: a boot rollback keeps the cycle open across its
// reboot, with the restore recorded; the next boot finds the previous
// release healthy and closes the cycle without stopping, restoring or
// rebooting again.
func (f *bootconfirmFixture) expectRestoredAndClose(t *testing.T) {
	t.Helper()
	marker, err := f.layout.ReadPendingMarker()
	if err != nil || marker == nil || marker.RestoredAt == "" || marker.Phase != PhaseRollbackInProgress {
		t.Fatalf("expected a restored rollback kept open across its reboot, got %+v err %v", marker, err)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "rollback_restored" {
		t.Fatalf("expected rollback_restored before the reboot, got %+v", r)
	}
	services, system := &fakeServices{}, &fakeSystemManager{}
	if err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if marker, err := f.layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("expected the next boot to close the rollback, got %+v err %v", marker, err)
	}
	if services.stopCalls != 0 || system.rebootCalls != 0 {
		t.Fatalf("closing must not stop or reboot: stops=%d reboots=%d", services.stopCalls, system.rebootCalls)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "rolled_back" {
		t.Fatalf("expected rolled_back, got %+v", r)
	}
}

// ---------------------------------------------------------------------
// Marker I/O
// ---------------------------------------------------------------------

func TestPendingMarkerMissingReturnsNil(t *testing.T) {
	f := newBootconfirmFixture(t)
	marker, err := f.layout.ReadPendingMarker()
	if err != nil || marker != nil {
		t.Fatalf("expected nil, nil for no marker, got %+v, %v", marker, err)
	}
}

func TestPendingMarkerCreateReadDelete(t *testing.T) {
	f := newBootconfirmFixture(t)
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", "/backups/x"); err != nil {
		t.Fatal(err)
	}
	marker, err := f.layout.ReadPendingMarker()
	if err != nil || marker == nil {
		t.Fatalf("expected a marker, got %+v, %v", marker, err)
	}
	if marker.Schema != 1 || marker.CandidateVersion != "0.2.0" || marker.PreviousVersion != "0.1.0" ||
		marker.BackupDir != "/backups/x" || marker.Phase != PhaseAwaitingBootConfirmation || marker.BootAttempts != 0 {
		t.Fatalf("unexpected marker content: %+v", marker)
	}
	if marker.ActivatedAt == "" || marker.PhaseChangedAt == "" {
		t.Fatalf("expected timestamps to be set: %+v", marker)
	}
	if err := f.layout.DeletePendingMarker(); err != nil {
		t.Fatal(err)
	}
	marker, err = f.layout.ReadPendingMarker()
	if err != nil || marker != nil {
		t.Fatalf("expected marker gone after delete, got %+v, %v", marker, err)
	}
	// Deleting again must be a safe no-op (rollback resumption relies on
	// this).
	if err := f.layout.DeletePendingMarker(); err != nil {
		t.Fatalf("expected deleting an already-absent marker to be a no-op, got %v", err)
	}
}

func TestPendingMarkerRejectsUnknownSchema(t *testing.T) {
	f := newBootconfirmFixture(t)
	path := filepath.Join(f.layout.StateDir(), "pending.json")
	if err := os.WriteFile(path, []byte(`{"schema":99,"candidate_version":"x"}`), 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := f.layout.ReadPendingMarker(); err == nil {
		t.Fatal("expected an error for an unsupported marker schema")
	}
}

func TestPendingMarkerCorruptJSON(t *testing.T) {
	f := newBootconfirmFixture(t)
	path := filepath.Join(f.layout.StateDir(), "pending.json")
	if err := os.WriteFile(path, []byte(`{not valid json`), 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := f.layout.ReadPendingMarker(); err == nil {
		t.Fatal("expected an error for corrupt marker JSON")
	}
}

func TestIncrementBootAttemptsAndTransitionPhaseResetsIt(t *testing.T) {
	f := newBootconfirmFixture(t)
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", "/backups/x"); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	marker2, err := f.layout.IncrementBootAttempts(*marker)
	if err != nil || marker2.BootAttempts != 1 {
		t.Fatalf("expected boot_attempts=1, got %+v err %v", marker2, err)
	}
	marker3, err := f.layout.IncrementBootAttempts(marker2)
	if err != nil || marker3.BootAttempts != 2 {
		t.Fatalf("expected boot_attempts=2, got %+v err %v", marker3, err)
	}
	reread, _ := f.layout.ReadPendingMarker()
	if reread.BootAttempts != 2 {
		t.Fatalf("expected the increment to be durable, got %+v", reread)
	}

	marker4, err := f.layout.TransitionPhase(marker3, PhaseRollbackInProgress)
	if err != nil || marker4.Phase != PhaseRollbackInProgress || marker4.BootAttempts != 0 {
		t.Fatalf("expected phase transition to reset boot_attempts to 0, got %+v err %v", marker4, err)
	}
}

// ---------------------------------------------------------------------
// awaiting_boot_confirmation
// ---------------------------------------------------------------------

func TestBootConfirmAwaitingConfirmsOnHealthSuccess(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("db")); err != nil {
		t.Fatal(err)
	}

	system := &fakeSystemManager{}
	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: false}, system)
	if err := bc.Run(context.Background()); err != nil {
		t.Fatalf("expected Run to succeed, got %v", err)
	}
	if marker, err := f.layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("expected marker deleted after confirmation, got %+v err %v", marker, err)
	}
	confirmed, err := f.layout.ReadConfirmedVersion()
	if err != nil || confirmed != "0.2.0" {
		t.Fatalf("expected confirmed-version=0.2.0, got %q err %v", confirmed, err)
	}
	if len(system.noBlockStarted) != 1 || system.noBlockStarted[0] != "mupibox-runtime-dependencies-sync.service" {
		t.Fatalf("expected the runtime-dependencies-sync unit to be triggered post-confirmation, got %v", system.noBlockStarted)
	}
	if system.rebootCalls != 0 {
		t.Fatal("a confirmed boot must not trigger a reboot")
	}
	status, err := bc.Status.Read()
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateDone || status.Stage != StageComplete || status.CurrentVersion != "0.2.0" {
		t.Fatalf("confirmed boot must finalize update status, got %+v", status)
	}
}

func TestBootConfirmAwaitingCandidateNotDurableCleansUpWithoutRollback(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0") // Activate(candidate) never became durable: current is still previous.
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("db")); err != nil {
		t.Fatal(err)
	}

	// The previous release runs healthy on the data: nothing to restore.
	// (Unhealthy: TestBootConfirmAwaitingWithPreviousActiveRestoresWhenUnhealthy.)
	services := &fakeServices{}
	bc := f.bootConfirm(services, fakeHealth{}, &fakeSystemManager{})
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if marker, err := f.layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("expected marker cleaned up, got %+v err %v", marker, err)
	}
	if services.stopCalls != 0 {
		t.Fatal("nothing should be stopped/rolled back when the candidate was never durably activated")
	}
}

func TestBootConfirmAwaitingUnknownCurrentVersionIsInconsistent(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.makeRelease("0.2.0", nil, true)
	f.makeRelease("0.3.0", nil, true)
	f.activate("0.3.0") // matches neither candidate (0.2.0) nor previous (0.1.0)
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("db")); err != nil {
		t.Fatal(err)
	}

	services := &fakeServices{}
	bc := f.bootConfirm(services, fakeHealth{fail: false}, &fakeSystemManager{})
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if marker, err := f.layout.ReadPendingMarker(); err != nil || marker == nil {
		t.Fatal("an inconsistent current version must NOT cause the marker to be deleted")
	}
	if services.stopCalls != 0 {
		t.Fatal("an inconsistent state must never trigger automatic rollback actions")
	}
}

func TestBootConfirmAwaitingSecondFailedBootTriggersRollback(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("db")); err != nil {
		t.Fatal(err)
	}

	services := &fakeServices{}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, fakeHealth{fail: true}, system)

	// First failed boot: attempt 1, stays in awaiting (cap is 2).
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if marker == nil || marker.Phase != PhaseAwaitingBootConfirmation || marker.BootAttempts != 1 {
		t.Fatalf("expected to still be awaiting after one failed boot, got %+v", marker)
	}
	if services.stopCalls != 0 {
		t.Fatal("must not roll back after only one failed boot")
	}

	// Second failed boot: exceeds the cap, must roll back to 0.1.0.
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, _ := f.layout.CurrentVersion()
	if current != "0.1.0" {
		t.Fatalf("expected rollback to 0.1.0 after the second failed boot, got %q", current)
	}
	f.expectRestoredAndClose(t)
}

// ---------------------------------------------------------------------
// rollback_in_progress
// ---------------------------------------------------------------------

func TestBootConfirmRollbackRestoresPreviousVersionRuntimeAndDB(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", map[string]string{"mupibox-ng.service": "unit-A"}, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", map[string]string{"mupibox-ng.service": "unit-B"}, true)
	backupDir := f.makeBackup("restored-db-content")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backupDir); err != nil {
		t.Fatal(err)
	}
	f.activate("0.2.0")
	// Simulate B's own runtime sync having already overwritten the unit
	// file, and the live DB having been changed since the backup.
	if err := os.WriteFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service"), []byte("unit-B"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.paths.Database, []byte("candidate-modified-db"), 0644); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}

	services := &fakeServices{}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, fakeHealth{fail: true}, system)
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	current, _ := f.layout.CurrentVersion()
	if current != "0.1.0" {
		t.Fatalf("expected current=0.1.0, got %q", current)
	}
	unitContent, err := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service"))
	if err != nil || string(unitContent) != "unit-A" {
		t.Fatalf("expected the release-runtime unit restored to A's content, got %q err %v", unitContent, err)
	}
	dbContent, err := os.ReadFile(f.paths.Database)
	if err != nil || string(dbContent) != "restored-db-content" {
		t.Fatalf("expected the DB restored from backup, got %q err %v", dbContent, err)
	}
	if services.stopCalls == 0 {
		t.Fatal("expected release-runtime services to be stopped during rollback")
	}
	if system.daemonReloadCalls == 0 {
		t.Fatal("expected daemon-reload during runtime restore")
	}
	if system.rebootCalls != 1 {
		t.Fatalf("expected exactly one reboot after a completed rollback, got %d", system.rebootCalls)
	}
	f.expectRestoredAndClose(t)
	confirmed, _ := f.layout.ReadConfirmedVersion()
	if confirmed != "0.1.0" {
		t.Fatalf("expected confirmed-version=0.1.0 after rollback, got %q", confirmed)
	}
}

// TestBootConfirmRollbackResumesAfterInterruption is the scenario the
// design round's Revision 2 specifically flagged: Activate(previous)
// already happened (in an earlier, interrupted attempt) but Restore()
// never ran. The next invocation must recognize current==previous under
// rollback_in_progress and continue -- NOT treat it as already done, and
// NOT delete the marker via the awaiting-phase mismatch rule (which does
// not apply here).
func TestBootConfirmRollbackResumesAfterInterruption(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	backupDir := f.makeBackup("restored-db-content")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backupDir); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	marker2, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the interrupted attempt: Activate(previous) already
	// happened (current==previous already), one boot_attempts increment
	// already recorded, but Restore() never ran (DB still has the
	// candidate's content).
	f.activate("0.1.0")
	if _, err := f.layout.IncrementBootAttempts(marker2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.paths.Database, []byte("candidate-modified-db"), 0644); err != nil {
		t.Fatal(err)
	}

	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: true}, &fakeSystemManager{})
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	current, _ := f.layout.CurrentVersion()
	if current != "0.1.0" {
		t.Fatalf("expected current to remain 0.1.0, got %q", current)
	}
	dbContent, err := os.ReadFile(f.paths.Database)
	if err != nil || string(dbContent) != "restored-db-content" {
		t.Fatalf("expected the resumed rollback to still restore the DB, got %q err %v", dbContent, err)
	}
	f.expectRestoredAndClose(t)
}

func TestBootConfirmRollbackCapTriggersRecoveryFailed(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.makeRelease("0.2.0", nil, true)
	backupDir := f.makeBackup("db")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backupDir); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	marker2, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress)
	if err != nil {
		t.Fatal(err)
	}
	// Pre-set boot_attempts to the cap so the very next attempt exceeds it.
	marker2.BootAttempts = maxRollbackBootAttempts
	if err := f.layout.writePendingMarker(marker2); err != nil {
		t.Fatal(err)
	}
	f.activate("0.2.0") // current==candidate, a valid rollback-phase value

	system := &fakeSystemManager{}
	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: true}, system)
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	marker3, err := f.layout.ReadPendingMarker()
	if err != nil || marker3 == nil || marker3.Phase != PhaseRecoveryFailed {
		t.Fatalf("expected phase=recovery_failed, got %+v err %v", marker3, err)
	}
	if system.rebootCalls != 0 {
		t.Fatal("recovery_failed must never trigger an automatic reboot")
	}

	// A subsequent boot must take NO further automatic action.
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	marker4, _ := f.layout.ReadPendingMarker()
	if marker4.Phase != PhaseRecoveryFailed || marker4.BootAttempts != marker3.BootAttempts {
		t.Fatalf("expected recovery_failed to be a stable no-op, got %+v", marker4)
	}
}

func TestBootConfirmRollbackVerificationFailureGoesToRecoveryFailed(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	// An empty backup file: Restore() copies it as-is (a no-op copy of an
	// empty file over the real one), leaving the database empty --
	// verifyRolledBack's size check must catch this.
	backupDir := f.makeBackup("")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backupDir); err != nil {
		t.Fatal(err)
	}
	f.activate("0.2.0")
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}

	system := &fakeSystemManager{}
	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: true}, system)
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	result, err := f.layout.ReadPendingMarker()
	if err != nil || result == nil || result.Phase != PhaseRecoveryFailed {
		t.Fatalf("expected phase=recovery_failed after a verification failure, got %+v err %v", result, err)
	}
	if system.rebootCalls != 0 {
		t.Fatal("a verification failure must not trigger a reboot")
	}
}

// ---------------------------------------------------------------------
// Recovery bootstrap
// ---------------------------------------------------------------------

func TestInstallRecoveryBootstrapDoesNotDependOnPreviousRelease(t *testing.T) {
	f := newBootconfirmFixture(t)
	candidateDir := f.makeRelease("0.2.0", nil, true)
	// No "previous" release exists at all -- this must not matter.
	if err := f.layout.InstallRecoveryBootstrap(candidateDir, "0.2.0"); err != nil {
		t.Fatalf("expected bootstrap install to succeed with no previous release, got %v", err)
	}
	data, err := os.ReadFile(f.layout.RecoveryBinPath())
	if err != nil || string(data) != "boot-confirm-0.2.0" {
		t.Fatalf("expected recovery binary installed, got %q err %v", data, err)
	}
	versionData, err := os.ReadFile(f.layout.RecoveryVersionPath())
	if err != nil || strings.TrimSpace(string(versionData)) != "0.2.0" {
		t.Fatalf("expected recovery/VERSION=0.2.0, got %q err %v", versionData, err)
	}
}

func TestInstallRecoveryBootstrapMissingBinaryFailsWithNoSideEffects(t *testing.T) {
	f := newBootconfirmFixture(t)
	candidateDir := f.makeRelease("0.2.0", nil, false) // deliberately no bootstrap files
	if err := f.layout.InstallRecoveryBootstrap(candidateDir, "0.2.0"); err == nil {
		t.Fatal("expected an error when the candidate release ships no recovery binary")
	}
	if _, err := os.Stat(f.layout.RecoveryBinPath()); !os.IsNotExist(err) {
		t.Fatalf("expected no recovery binary to have been installed, stat err=%v", err)
	}
	if _, err := os.Stat(f.layout.RecoveryVersionPath()); !os.IsNotExist(err) {
		t.Fatalf("expected no recovery/VERSION to have been written, stat err=%v", err)
	}
}

// TestRecoveryBootstrapSurvivesRollbackToReleaseThatPredatesIt is the
// core acceptance scenario in unit-test form: A never shipped the
// recovery bootstrap at all; B introduced it. After a full rollback from
// B back to A, the recovery binary/unit must be exactly as B installed
// them -- untouched by the release-runtime restore, which only knows
// about A's (bootstrap-less) deploy/ contents.
func TestRecoveryBootstrapSurvivesRollbackToReleaseThatPredatesIt(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", map[string]string{"mupibox-ng.service": "unit-A"}, false) // predates INST-001
	f.activate("0.1.0")
	candidateDir := f.makeRelease("0.2.0", map[string]string{"mupibox-ng.service": "unit-B"}, true)
	if err := f.layout.InstallRecoveryBootstrap(candidateDir, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	backupDir := f.makeBackup("db")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", backupDir); err != nil {
		t.Fatal(err)
	}
	f.activate("0.2.0")
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}

	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: true}, &fakeSystemManager{})
	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	current, _ := f.layout.CurrentVersion()
	if current != "0.1.0" {
		t.Fatalf("expected rollback to 0.1.0, got %q", current)
	}
	// The whole point: A never knew about this file, yet it must survive.
	data, err := os.ReadFile(f.layout.RecoveryBinPath())
	if err != nil || string(data) != "boot-confirm-0.2.0" {
		t.Fatalf("expected recovery bootstrap to survive the rollback unchanged, got %q err %v", data, err)
	}
	unitData, err := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, recoveryUnitName))
	if err != nil || !strings.Contains(string(unitData), "0.2.0") {
		t.Fatalf("expected the recovery unit to survive the rollback unchanged, got %q err %v", unitData, err)
	}
	// A's own unit must have been correctly restored alongside it.
	ngUnit, err := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service"))
	if err != nil || string(ngUnit) != "unit-A" {
		t.Fatalf("expected mupibox-ng.service restored to A's content, got %q err %v", ngUnit, err)
	}
}

// ---------------------------------------------------------------------
// RuntimeFileSetFor / SyncReleaseRuntime (WantedSet)
// ---------------------------------------------------------------------

func TestRuntimeFileSetForExcludesRecoveryUnit(t *testing.T) {
	f := newBootconfirmFixture(t)
	dir := f.makeRelease("0.2.0", map[string]string{"mupibox-ng.service": "x", "mupibox-extra.timer": "y"}, true)
	set, err := RuntimeFileSetFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := set.Units[recoveryUnitName]; present {
		t.Fatal("the recovery unit must never be part of a release's wanted set")
	}
	if _, present := set.Units["mupibox-ng.service"]; !present {
		t.Fatal("expected mupibox-ng.service in the wanted set")
	}
	if _, present := set.Units["mupibox-extra.timer"]; !present {
		t.Fatal("expected mupibox-extra.timer in the wanted set")
	}
}

func TestRuntimeFileSetForEmptyReleaseDirIsEmptySet(t *testing.T) {
	set, err := RuntimeFileSetFor("")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Units) != 0 || len(set.Dropins) != 0 {
		t.Fatalf("expected an empty set for an empty release dir, got %+v", set)
	}
}

func TestSyncReleaseRuntimeInstallsWantedAndRemovesOrphans(t *testing.T) {
	f := newBootconfirmFixture(t)
	aDir := f.makeRelease("0.1.0", map[string]string{"mupibox-ng.service": "unit-A"}, true)
	bDir := f.makeRelease("0.2.0", map[string]string{
		"mupibox-ng.service":        "unit-B",
		"mupibox-new-feature.timer": "new-timer-B",
	}, true)
	aSet, _ := RuntimeFileSetFor(aDir)
	bSet, _ := RuntimeFileSetFor(bDir)

	// Forward sync (A -> B): install B's units, nothing to remove (A had
	// no timer B didn't already have).
	system := &fakeSystemManager{}
	if err := SyncReleaseRuntime(context.Background(), system, f.layout.SystemdUnitDir, bSet, aSet); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service")); string(data) != "unit-B" {
		t.Fatalf("expected B's unit installed, got %q", data)
	}
	if _, err := os.Stat(filepath.Join(f.layout.SystemdUnitDir, "mupibox-new-feature.timer")); err != nil {
		t.Fatalf("expected B's new timer installed: %v", err)
	}
	if len(system.disabledUnits) != 0 {
		t.Fatalf("forward sync must not remove anything, got disabled=%v", system.disabledUnits)
	}

	// Rollback (B -> A): A's content restored, B's new timer disabled and
	// removed.
	system2 := &fakeSystemManager{}
	if err := SyncReleaseRuntime(context.Background(), system2, f.layout.SystemdUnitDir, aSet, bSet); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service")); string(data) != "unit-A" {
		t.Fatalf("expected A's unit restored, got %q", data)
	}
	if _, err := os.Stat(filepath.Join(f.layout.SystemdUnitDir, "mupibox-new-feature.timer")); !os.IsNotExist(err) {
		t.Fatalf("expected B's orphaned timer removed, stat err=%v", err)
	}
	if len(system2.disabledUnits) != 1 || system2.disabledUnits[0] != "mupibox-new-feature.timer" {
		t.Fatalf("expected the orphaned timer to be disabled, got %v", system2.disabledUnits)
	}
	if system2.daemonReloadCalls == 0 {
		t.Fatal("expected daemon-reload after the cleanup")
	}
}

func TestSyncReleaseRuntimeNeverTouchesForeignFiles(t *testing.T) {
	f := newBootconfirmFixture(t)
	// A foreign unit's drop-in directory with an unrelated file that
	// merely happens to live alongside a MuPiBox-owned drop-in.
	foreignDir := filepath.Join(f.layout.SystemdUnitDir, "smbd.service.d")
	if err := os.MkdirAll(foreignDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreignDir, "10-something-else.conf"), []byte("not ours"), 0644); err != nil {
		t.Fatal(err)
	}
	// A wants the samba drop-in; B does not.
	aDir := f.makeRelease("0.1.0", map[string]string{"mupibox-samba-after-ui.conf": "samba-drop-in-A"}, true)
	bDir := f.makeRelease("0.2.0", nil, true)
	aSet, _ := RuntimeFileSetFor(aDir)
	bSet, _ := RuntimeFileSetFor(bDir)

	system := &fakeSystemManager{}
	if err := SyncReleaseRuntime(context.Background(), system, f.layout.SystemdUnitDir, aSet, RuntimeFileSet{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(foreignDir, "80-mupibox-after-ui.conf")); err != nil {
		t.Fatalf("expected A's drop-in installed: %v", err)
	}

	// Now roll back from A's wanted set to B's (B does not want the
	// drop-in) -- only the fixed MuPiBox-owned name may be removed.
	if err := SyncReleaseRuntime(context.Background(), system, f.layout.SystemdUnitDir, bSet, aSet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(foreignDir, "80-mupibox-after-ui.conf")); !os.IsNotExist(err) {
		t.Fatalf("expected the MuPiBox drop-in removed, stat err=%v", err)
	}
	data, err := os.ReadFile(filepath.Join(foreignDir, "10-something-else.conf"))
	if err != nil || string(data) != "not ours" {
		t.Fatalf("a foreign file in the same .d directory must never be touched, got %q err %v", data, err)
	}
}

func TestSyncReleaseRuntimeIdempotent(t *testing.T) {
	f := newBootconfirmFixture(t)
	dir := f.makeRelease("0.1.0", map[string]string{"mupibox-ng.service": "unit-A"}, true)
	set, _ := RuntimeFileSetFor(dir)
	system := &fakeSystemManager{}
	for i := 0; i < 3; i++ {
		if err := SyncReleaseRuntime(context.Background(), system, f.layout.SystemdUnitDir, set, RuntimeFileSet{}); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(f.layout.SystemdUnitDir, "mupibox-ng.service"))
	if err != nil || string(data) != "unit-A" {
		t.Fatalf("expected stable content after repeated syncs, got %q err %v", data, err)
	}
}

// ---------------------------------------------------------------------
// Reboot fallback
// ---------------------------------------------------------------------

func TestRebootOrFallbackSucceedsFirstTry(t *testing.T) {
	f := newBootconfirmFixture(t)
	system := &fakeSystemManager{}
	services := &fakeServices{}
	bc := f.bootConfirm(services, fakeHealth{}, system)
	status := bc.rebootOrFallback(context.Background())
	if status != "ok" || system.rebootCalls != 1 {
		t.Fatalf("expected a single successful reboot, got status=%q calls=%d", status, system.rebootCalls)
	}
	if services.startCalls != 0 {
		t.Fatal("must not fall back to a live start when reboot succeeds")
	}
}

func TestRebootOrFallbackRetriesThenFallsBackToLiveStart(t *testing.T) {
	f := newBootconfirmFixture(t)
	system := &fakeSystemManager{failReboot: true}
	services := &fakeServices{}
	bc := f.bootConfirm(services, fakeHealth{}, system)
	status := bc.rebootOrFallback(context.Background())
	if system.rebootCalls != 3 {
		t.Fatalf("expected 3 bounded reboot attempts, got %d", system.rebootCalls)
	}
	if services.startCalls != 1 {
		t.Fatalf("expected a live service start as the fallback, got %d", services.startCalls)
	}
	if !strings.Contains(status, "failed_after_retries") {
		t.Fatalf("expected a diagnostic status describing the fallback, got %q", status)
	}
}

// An empty release payload must never replace the working systemd unit.
// systemd interprets zero-byte unit files as masked, making the box
// unusable even though the release version was already confirmed.
func TestDurableCopyFileRejectsEmptySource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "empty.service")
	dst := filepath.Join(dir, "live.service")
	if err := os.WriteFile(src, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("[Unit]\nDescription=working\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := durableCopyFile(src, dst, 0644); err == nil {
		t.Fatal("expected an error for empty source")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "[Unit]\nDescription=working\n" {
		t.Fatalf("live systemd unit was damaged: %q, %v", got, err)
	}
}

// A shared fixed <dest>.tmp file is unsafe when two updater paths overlap.
// Unique sibling staging files must allow all concurrent writes to finish;
// the final destination is always one complete writer's contents.
func TestDurableWriteFileConcurrentWriters(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "mupibox-ng.service")
	const workers = 8
	payloads := make([]string, workers)
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		payloads[i] = "[Unit]\nDescription=" + strings.Repeat(string(rune('A'+i)), 4096) + "\n"
		wg.Add(1)
		go func(data string) {
			defer wg.Done()
			errs <- durableWriteFile(dst, []byte(data), 0644)
		}(payloads[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent atomic write failed: %v", err)
		}
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	valid := false
	for _, payload := range payloads {
		if string(got) == payload {
			valid = true
			break
		}
	}
	if !valid {
		t.Fatalf("destination is partial or corrupt: size=%d", len(got))
	}
	if stale, err := filepath.Glob(filepath.Join(filepath.Dir(dst), ".mupibox-ng.service.tmp-*")); err != nil || len(stale) != 0 {
		t.Fatalf("stale temporary files: %v, %v", stale, err)
	}
}

// hangingHealth models a request that never returns on its own.
type hangingHealth struct{}

func (hangingHealth) Healthy(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// HealthTimeout used to be checked only between attempts: one hanging
// request consumed the whole 90 s run, leaving no time for the rollback.
func TestBootConfirmHealthyHonorsTimeoutWithHangingCheck(t *testing.T) {
	f := newBootconfirmFixture(t)
	bc := f.bootConfirm(&fakeServices{}, hangingHealth{}, &fakeSystemManager{})
	bc.HealthTimeout = 300 * time.Millisecond
	done := make(chan bool, 1)
	start := time.Now()
	go func() { done <- bc.healthy(context.Background()) }()
	select {
	case healthy := <-done:
		if healthy {
			t.Fatal("a hanging check must not count as healthy")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("healthy() overran its %s budget: %s", bc.HealthTimeout, elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("healthy() ignored HealthTimeout while a check hung")
	}
}

// When the health loop has used up most of the run, the rollback must not
// start in this run (systemd would cut it off after the services were
// stopped). The box reboots instead and the next boot rolls back with a
// full budget.
func TestBootConfirmDefersRollbackWhenRunBudgetIsShort(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", map[string]string{"mupibox-ng.service": "unit-A"}, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", map[string]string{"mupibox-ng.service": "unit-B"}, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("restored-db")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.paths.Database, []byte("candidate-db"), 0644); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.IncrementBootAttempts(*marker); err != nil { // first failed boot already happened
		t.Fatal(err)
	}

	services := &fakeServices{}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, fakeHealth{fail: true}, system)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // less than the 45 s rollback minimum
	defer cancel()
	if err := bc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	marker, _ = f.layout.ReadPendingMarker()
	if marker == nil || marker.Phase != PhaseRollbackInProgress || marker.BootAttempts != 0 {
		t.Fatalf("expected a durable rollback_in_progress marker with a fresh budget, got %+v", marker)
	}
	if services.stopCalls != 0 {
		t.Fatal("services must not be stopped in a run without enough time for the rollback")
	}
	if current, _ := f.layout.CurrentVersion(); current != "0.2.0" {
		t.Fatalf("nothing may be switched yet, current=%q", current)
	}
	if system.rebootCalls != 1 {
		t.Fatalf("expected one reboot to start the rollback on the next boot, got %d", system.rebootCalls)
	}
	raw, _ := os.ReadFile(filepath.Join(f.layout.StateDir(), "last-boot-confirm.json"))
	var result BootConfirmResult
	if err := json.Unmarshal(raw, &result); err != nil || result.Result != "rollback_scheduled" {
		t.Fatalf("last-boot-confirm.json=%s err=%v", raw, err)
	}

	// Next boot: a fresh run.
	next, cancelNext := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancelNext()
	if err := bc.Run(next); err != nil {
		t.Fatal(err)
	}
	if current, _ := f.layout.CurrentVersion(); current != "0.1.0" {
		t.Fatalf("expected rollback to 0.1.0 on the next boot, got %q", current)
	}
	if db, _ := os.ReadFile(f.paths.Database); string(db) != "restored-db" {
		t.Fatalf("database not restored: %q", db)
	}
	f.expectRestoredAndClose(t)
}

// With enough time left the rollback still runs in the same boot.
func TestBootConfirmRollsBackInSameRunWithEnoughBudget(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.activate("0.1.0")
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("db")); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.IncrementBootAttempts(*marker); err != nil {
		t.Fatal(err)
	}
	bc := f.bootConfirm(&fakeServices{}, fakeHealth{fail: true}, &fakeSystemManager{})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := bc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if current, _ := f.layout.CurrentVersion(); current != "0.1.0" {
		t.Fatalf("expected the rollback in the same run, current=%q", current)
	}
}
