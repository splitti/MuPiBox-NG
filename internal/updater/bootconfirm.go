// Package updater, this file: INST-001 boot-time update confirmation and
// crash-safe rollback.
//
// The problem this solves: Engine.Install's existing in-process health
// check (see engine.go) can only prove a freshly-activated release starts
// up within the SAME live process that performed the update. It cannot
// prove the release survives a real, cold boot -- a different boot order,
// a systemd unit dependency issue, or simply a later, unrelated reboot can
// still leave the box running an activated-but-never-actually-booted
// release with no automatic way back.
//
// The fix is a small, file-based state machine:
//
//   - <Root>/state/pending.json exists for exactly as long as a
//     candidate release is "in flight": written durably BEFORE
//     Layout.Activate ever touches CurrentLink, deleted only after either
//     a real boot has confirmed the candidate healthy, or a rollback to
//     the previous release has been fully verified. Its mere
//     existence/non-existence, plus its "phase" field, is the single
//     source of truth every decision in this file is based on -- no
//     second, competing notion of "which version is safe" exists
//     anywhere else (see ConfirmedVersion's doc comment).
//
//   - <Root>/recovery/{bin/mupibox-boot-confirm,VERSION} is a stable
//     bootstrap outside every release directory and independent of
//     CurrentLink. It is installed BEFORE pending.json is ever created
//     (see Engine.Install), so by the time an open update exists, the
//     binary needed to resolve it is already durable on disk regardless
//     of which release CurrentLink later ends up pointing at -- including
//     a release that predates this mechanism entirely and never shipped
//     it. It is intentionally monotonic: a rollback never re-installs an
//     older recovery bootstrap, because the running boot-confirm process
//     IS that bootstrap and does not need an older copy of itself.
//
// Every mutation of these files goes through durableWriteFile/
// durableRemoveFile (temp file + fsync + rename + directory fsync, or
// remove + directory fsync) -- there is deliberately no second, weaker
// write path anywhere in this file.
package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------------
// Durable file I/O -- the one write/delete discipline every safety-
// relevant file in this package uses.
// ---------------------------------------------------------------------

// durableWriteFile writes data to path atomically: a temp file in the same
// directory (so the following rename is same-filesystem atomic) is
// written, fsynced and closed, then renamed onto path, then the
// containing directory is fsynced so the rename itself is durable across
// a crash. See the package doc comment -- this is the single write path
// pending.json, confirmed-version, last-boot-confirm.json and the
// recovery bootstrap files all use.
func durableWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// Unique temporary files avoid concurrent writers truncating each other's
	// staging file. A fixed <path>.tmp name can turn a successful write into
	// an empty or partial destination if two update paths overlap.
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return fsyncDir(dir)
}

// durableRemoveFile removes path (a no-op, not an error, if it does not
// exist) and fsyncs its containing directory so the removal itself is
// durable -- mirrors durableWriteFile's discipline for deletions.
func durableRemoveFile(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return fsyncDir(filepath.Dir(path))
}

func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// durableCopyFile copies src to dst using durableWriteFile's discipline,
// with dst's requested permission bits (never src's -- a release
// payload's on-disk mode is not trusted as the final system file mode).
func durableCopyFile(src, dst string, perm os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("refusing to replace %s with empty release file %s", dst, src)
	}
	return durableWriteFile(dst, data, perm)
}

// ---------------------------------------------------------------------
// pending.json
// ---------------------------------------------------------------------

// Phase is the open-update lifecycle pending.json records.
type Phase string

const (
	// PhaseAwaitingBootConfirmation: CandidateVersion has been activated
	// and is waiting for a real boot to prove it healthy.
	PhaseAwaitingBootConfirmation Phase = "awaiting_boot_confirmation"
	// PhaseRollbackInProgress: the candidate did not confirm (or exceeded
	// its boot-attempt budget); recovery back to PreviousVersion is
	// underway and must be resumable from scratch at any point.
	PhaseRollbackInProgress Phase = "rollback_in_progress"
	// PhaseRecoveryFailed: rollback itself did not complete within its
	// own boot-attempt budget, or CurrentVersion no longer matches either
	// version this marker knows about. Terminal -- no further automatic
	// action is ever taken while a marker is in this phase.
	PhaseRecoveryFailed Phase = "recovery_failed"
)

const pendingMarkerSchema = 1

// PendingMarker is the sole authoritative record of an open update/
// rollback cycle. PreviousVersion is captured directly from
// Layout.CurrentVersion() before Activate ever runs, so it never depends
// on ConfirmedVersion existing, being current, or even being introduced
// yet on a box upgrading to this mechanism for the first time.
type PendingMarker struct {
	Schema           int    `json:"schema"`
	CandidateVersion string `json:"candidate_version"`
	PreviousVersion  string `json:"previous_version"`
	BackupDir        string `json:"backup_dir"`
	Phase            Phase  `json:"phase"`
	BootAttempts     int    `json:"boot_attempts"`
	ActivatedAt      string `json:"activated_at"`
	PhaseChangedAt   string `json:"phase_changed_at"`
}

func (l Layout) pendingMarkerPath() string { return filepath.Join(l.StateDir(), "pending.json") }

// ReadPendingMarker returns nil, nil if no update/rollback is currently
// open.
func (l Layout) ReadPendingMarker() (*PendingMarker, error) {
	data, err := os.ReadFile(l.pendingMarkerPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m PendingMarker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse pending marker: %w", err)
	}
	if m.Schema != pendingMarkerSchema {
		return nil, fmt.Errorf("unsupported pending marker schema %d (expected %d)", m.Schema, pendingMarkerSchema)
	}
	return &m, nil
}

func (l Layout) writePendingMarker(m PendingMarker) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return durableWriteFile(l.pendingMarkerPath(), data, 0640)
}

// CreatePendingMarker durably records the start of an open update cycle.
// Must be called with previousVersion already read from
// Layout.CurrentVersion() BEFORE Activate(candidateVersion) runs.
func (l Layout) CreatePendingMarker(candidateVersion, previousVersion, backupDir string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return l.writePendingMarker(PendingMarker{
		Schema: pendingMarkerSchema, CandidateVersion: candidateVersion, PreviousVersion: previousVersion,
		BackupDir: backupDir, Phase: PhaseAwaitingBootConfirmation, BootAttempts: 0,
		ActivatedAt: now, PhaseChangedAt: now,
	})
}

// IncrementBootAttempts durably increments boot_attempts -- the first
// action taken every time a boot-confirm run observes an existing marker,
// before any other decision, so a crash mid-evaluation is never invisible
// to the next boot.
func (l Layout) IncrementBootAttempts(m PendingMarker) (PendingMarker, error) {
	m.BootAttempts++
	if err := l.writePendingMarker(m); err != nil {
		return m, err
	}
	return m, nil
}

// TransitionPhase durably moves the marker to a new phase, resetting
// BootAttempts to 0 -- each phase gets its own independent attempt
// budget (see maxAwaitingBootAttempts/maxRollbackBootAttempts).
func (l Layout) TransitionPhase(m PendingMarker, phase Phase) (PendingMarker, error) {
	m.Phase = phase
	m.BootAttempts = 0
	m.PhaseChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := l.writePendingMarker(m); err != nil {
		return m, err
	}
	return m, nil
}

// DeletePendingMarker closes out an update cycle -- called only after a
// candidate has confirmed healthy, or after a rollback has been fully
// verified. Never called speculatively.
func (l Layout) DeletePendingMarker() error {
	return durableRemoveFile(l.pendingMarkerPath())
}

// ---------------------------------------------------------------------
// confirmed-version -- diagnostic only, never read by any recovery
// decision (see package doc: pending.json's own PreviousVersion is the
// sole authority for an open cycle; the absence of pending.json already
// means CurrentVersion() is confirmed, with no separate file needed to
// know that).
// ---------------------------------------------------------------------

func (l Layout) confirmedVersionPath() string {
	return filepath.Join(l.StateDir(), "confirmed-version")
}

func (l Layout) WriteConfirmedVersion(version string) error {
	return durableWriteFile(l.confirmedVersionPath(), []byte(version+"\n"), 0640)
}

func (l Layout) ReadConfirmedVersion() (string, error) {
	data, err := os.ReadFile(l.confirmedVersionPath())
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// ---------------------------------------------------------------------
// last-boot-confirm.json -- diagnostic only, survives independently of
// pending.json.
// ---------------------------------------------------------------------

type BootConfirmResult struct {
	Result           string `json:"result"` // confirmed|rolled_back|inconsistent|recovery_failed
	CandidateVersion string `json:"candidate_version,omitempty"`
	FromVersion      string `json:"from_version,omitempty"`
	ToVersion        string `json:"to_version,omitempty"`
	Reason           string `json:"reason,omitempty"`
	RebootStatus     string `json:"reboot_status,omitempty"`
	At               string `json:"at"`
}

func (l Layout) lastBootConfirmPath() string {
	return filepath.Join(l.StateDir(), "last-boot-confirm.json")
}

func (l Layout) WriteLastBootConfirm(r BootConfirmResult) error {
	if r.At == "" {
		r.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	// Every outcome also goes to the update log (cmd/mupibox-boot-confirm
	// points the log package at it).
	log.Printf("boot-confirm: result=%s candidate=%s from=%s to=%s reboot=%s reason=%s", r.Result, r.CandidateVersion, r.FromVersion, r.ToVersion, r.RebootStatus, r.Reason)
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return durableWriteFile(l.lastBootConfirmPath(), data, 0640)
}

// ---------------------------------------------------------------------
// Recovery bootstrap installation.
// ---------------------------------------------------------------------

// recoveryUnitName is the fixed name of the recovery unit -- excluded by
// name, everywhere, from the release-runtime WantedSet/cleanup mechanism
// (see RuntimeFileSetFor).
const recoveryUnitName = "mupibox-boot-confirm.service"

func (l Layout) recoveryUnitDestPath() string {
	return filepath.Join(l.systemdUnitDir(), recoveryUnitName)
}

// InstallRecoveryBootstrap atomically installs the recovery binary and
// its systemd unit from an extracted candidate release's payload
// directory to the stable recovery paths (never touched by Activate,
// release-runtime sync, or rollback cleanup). Must succeed BEFORE any
// transactional update state (pending.json, backup, Activate) is
// created: on failure the caller aborts the whole update with no side
// effects, since nothing else has happened yet.
func (l Layout) InstallRecoveryBootstrap(candidateReleaseDir, candidateVersion string) error {
	srcBin := filepath.Join(candidateReleaseDir, "bin", "mupibox-boot-confirm")
	srcUnit := filepath.Join(candidateReleaseDir, "deploy", recoveryUnitName)
	if err := durableCopyFile(srcBin, l.RecoveryBinPath(), 0755); err != nil {
		return fmt.Errorf("install recovery binary: %w", err)
	}
	if err := durableCopyFile(srcUnit, l.recoveryUnitDestPath(), 0644); err != nil {
		return fmt.Errorf("install recovery unit: %w", err)
	}
	if err := durableWriteFile(l.RecoveryVersionPath(), []byte(candidateVersion+"\n"), 0644); err != nil {
		return fmt.Errorf("record recovery bootstrap version: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------
// Release-runtime WantedSet: which MuPiBox-owned systemd units, timers
// and drop-ins a release wants, deterministically derived from its own
// deploy/ directory -- never a separately maintained manifest.
// ---------------------------------------------------------------------

// knownDropins is the fixed, exhaustive list of MuPiBox-owned drop-in
// destinations this project has ever shipped. Deliberately NOT derived
// by scanning a release's deploy/ directory for "anything that looks
// like a drop-in" -- an unrelated file must never become a delete
// candidate just because it happens to live in one of these .d
// directories (they belong to foreign, non-MuPiBox units).
var knownDropins = []struct {
	sourceName string // file name in <release>/deploy/
	destPath   string // relative to Layout.systemdUnitDir()
}{
	{"mupibox-samba-after-ui.conf", filepath.Join("smbd.service.d", "80-mupibox-after-ui.conf")},
	{"mupibox-samba-after-ui.conf", filepath.Join("nmbd.service.d", "80-mupibox-after-ui.conf")},
	{"mupibox-wsdd2-after-ui.conf", filepath.Join("wsdd2.service.d", "80-mupibox-after-ui.conf")},
	{"mupibox-eeprom-after-ui.conf", filepath.Join("rpi-eeprom-update.service.d", "80-mupibox-after-ui.conf")},
	{"mupibox-bluetooth-after-ui.conf", filepath.Join("bluetooth.service.d", "80-mupibox-after-ui.conf")},
}

// RuntimeFileSet is one release's wanted set of MuPiBox-owned systemd
// files.
type RuntimeFileSet struct {
	// Units maps a basename (mupibox-foo.service / mupibox-foo.timer,
	// never the recovery unit) to its source path within a release
	// directory.
	Units map[string]string
	// Dropins maps a fixed, known destination path (relative to
	// Layout.systemdUnitDir()) to its source path within a release
	// directory.
	Dropins map[string]string
}

// RuntimeFileSetFor computes releaseDir's wanted set directly from its
// own deploy/ directory. releaseDir may be empty (no release, e.g. the
// very first update ever performed) -- returns an empty set, not an
// error.
func RuntimeFileSetFor(releaseDir string) (RuntimeFileSet, error) {
	set := RuntimeFileSet{Units: map[string]string{}, Dropins: map[string]string{}}
	if releaseDir == "" {
		return set, nil
	}
	deployDir := filepath.Join(releaseDir, "deploy")
	entries, err := os.ReadDir(deployDir)
	if err != nil {
		if os.IsNotExist(err) {
			return set, nil
		}
		return set, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == recoveryUnitName {
			continue // recovery infrastructure, never release-runtime
		}
		if strings.HasSuffix(name, ".service") || strings.HasSuffix(name, ".timer") {
			set.Units[name] = filepath.Join(deployDir, name)
		}
	}
	for _, d := range knownDropins {
		src := filepath.Join(deployDir, d.sourceName)
		if _, statErr := os.Stat(src); statErr == nil {
			set.Dropins[d.destPath] = src
		}
	}
	return set, nil
}

// ---------------------------------------------------------------------
// SystemManager -- the systemd operations bootconfirm/rollback need
// beyond ServiceController's Stop/Start. A real implementation shells
// out to systemctl (mirroring SystemctlServices in service.go); tests
// supply a fake.
// ---------------------------------------------------------------------

type SystemManager interface {
	DaemonReload(ctx context.Context) error
	DisableNow(ctx context.Context, unit string) error
	// Enable enables unit for the next boot, without starting it now (the
	// recovery unit's own ConditionPathExists decides that). Needed
	// specifically for the recovery bootstrap unit: unlike every other
	// release-runtime unit (already enabled once by the original
	// installer and merely overwritten in place on later syncs),
	// mupibox-boot-confirm.service is introduced for the first time by
	// whichever release first ships InstallRecoveryBootstrap and has no
	// earlier enablement to rely on -- see Engine.Install.
	Enable(ctx context.Context, unit string) error
	Reboot(ctx context.Context) error
}

// Systemctl is the real SystemManager.
type Systemctl struct {
	// run is test-only injection. Production uses runSystemctl.
	run func(context.Context, ...string) error
}

func (s Systemctl) command(ctx context.Context, args ...string) error {
	if s.run != nil {
		return s.run(ctx, args...)
	}
	return runSystemctl(ctx, args...)
}

func (s Systemctl) DaemonReload(ctx context.Context) error { return s.command(ctx, "daemon-reload") }
func (s Systemctl) DisableNow(ctx context.Context, unit string) error {
	return s.command(ctx, "disable", "--now", unit)
}
func (s Systemctl) Enable(ctx context.Context, unit string) error {
	return s.command(ctx, "enable", unit)
}
func (s Systemctl) Reboot(ctx context.Context) error { return s.command(ctx, "reboot") }

// StartNoBlock starts unit without waiting for it to finish -- used to
// trigger the post-confirmation, best-effort runtime-dependency sync
// without delaying boot-confirm's own exit.
func (s Systemctl) StartNoBlock(ctx context.Context, unit string) error {
	return s.command(ctx, "start", "--no-block", unit)
}

// ---------------------------------------------------------------------
// SyncReleaseRuntime installs targetSet's units/timers/drop-ins and
// removes anything priorSet wanted that targetSet does not -- used both
// for a normal update's post-activation sync (priorSet = the version
// being replaced) and for a rollback's runtime restore (priorSet = the
// candidate being abandoned). Never touches recoveryUnitName: both sets
// are only ever populated by RuntimeFileSetFor, which already excludes
// it, and the removal loop is additionally restricted to the
// mupibox-*/known-drop-in namespace by construction.
// ---------------------------------------------------------------------

func SyncReleaseRuntime(ctx context.Context, sysmgr SystemManager, systemdUnitDir string, targetSet, priorSet RuntimeFileSet) error {
	for name, src := range targetSet.Units {
		if err := durableCopyFile(src, filepath.Join(systemdUnitDir, name), 0644); err != nil {
			return fmt.Errorf("install unit %s: %w", name, err)
		}
	}
	for dest, src := range targetSet.Dropins {
		full := filepath.Join(systemdUnitDir, dest)
		if err := durableCopyFile(src, full, 0644); err != nil {
			return fmt.Errorf("install drop-in %s: %w", dest, err)
		}
	}

	orphanUnits := make([]string, 0, len(priorSet.Units))
	for name := range priorSet.Units {
		if _, stillWanted := targetSet.Units[name]; !stillWanted {
			orphanUnits = append(orphanUnits, name)
		}
	}
	sort.Strings(orphanUnits) // deterministic order, easier to reason about in logs/tests
	for _, name := range orphanUnits {
		if err := sysmgr.DisableNow(ctx, name); err != nil {
			log.Printf("WARNING: disable orphaned unit %s: %v", name, err)
		}
		if err := durableRemoveFile(filepath.Join(systemdUnitDir, name)); err != nil {
			return fmt.Errorf("remove orphaned unit %s: %w", name, err)
		}
	}

	orphanDropins := make([]string, 0, len(priorSet.Dropins))
	for dest := range priorSet.Dropins {
		if _, stillWanted := targetSet.Dropins[dest]; !stillWanted {
			orphanDropins = append(orphanDropins, dest)
		}
	}
	sort.Strings(orphanDropins)
	for _, dest := range orphanDropins {
		if err := durableRemoveFile(filepath.Join(systemdUnitDir, dest)); err != nil {
			return fmt.Errorf("remove orphaned drop-in %s: %w", dest, err)
		}
	}

	return sysmgr.DaemonReload(ctx)
}

// ---------------------------------------------------------------------
// BootConfirm -- the boot-time evaluation/rollback engine, run by
// cmd/mupibox-boot-confirm.
// ---------------------------------------------------------------------

const (
	maxAwaitingBootAttempts = 2
	maxRollbackBootAttempts = 3
)

type BootConfirm struct {
	Layout   Layout
	Paths    PersistentPaths
	Services ServiceController
	Health   HealthChecker
	System   SystemManager
	Status   *StatusStore
	// BackupRoot holds the pre-update backups; after a confirmed update the
	// oldest are pruned (KeepUpdateBackups). Empty disables pruning.
	BackupRoot string

	// HealthTimeout bounds the whole awaiting-confirmation health retry
	// loop (Pi-3 tolerant -- deliberately longer than the in-process
	// updater's own retryingHealthChecker, since a cold boot is slower
	// than a live restart).
	HealthTimeout time.Duration
	// HealthRetryDelay is the pause between health poll attempts.
	HealthRetryDelay time.Duration
	// HealthSettleDelay is how long to wait after the first successful
	// health check before re-checking once more, to catch a candidate
	// that starts and then crashes a few seconds later.
	HealthSettleDelay time.Duration
	// RebootRetryDelay is the pause between bounded reboot-command
	// retries (see rebootOrFallback).
	RebootRetryDelay time.Duration
	// RollbackMinBudget is the run time a rollback must still have left to
	// start right after the health evaluation; otherwise the box reboots
	// first and the next boot runs the rollback with a full budget.
	RollbackMinBudget time.Duration
}

func (b *BootConfirm) defaults() {
	if b.HealthTimeout <= 0 {
		b.HealthTimeout = 60 * time.Second
	}
	if b.HealthRetryDelay <= 0 {
		b.HealthRetryDelay = 2 * time.Second
	}
	if b.HealthSettleDelay <= 0 {
		b.HealthSettleDelay = 5 * time.Second
	}
	if b.RebootRetryDelay <= 0 {
		b.RebootRetryDelay = 3 * time.Second
	}
	if b.RollbackMinBudget <= 0 {
		b.RollbackMinBudget = 45 * time.Second
	}
}

// rollbackRebootTimeout bounds the reboot request that defers a rollback to
// the next boot, independent of the run context the health loop used up.
const rollbackRebootTimeout = 15 * time.Second

// Run is cmd/mupibox-boot-confirm's single entry point. Returns nil when
// there was nothing to do (no pending marker -- the systemd unit's
// ConditionPathExists already filters this out in production before the
// binary is even started) or the marker was handled (confirmed, rolled
// back, or moved to a terminal recovery_failed state); returns an error
// only for a genuinely unexpected I/O failure the caller should surface
// non-zero for.
func (b *BootConfirm) Run(ctx context.Context) error {
	b.defaults()
	marker, err := b.Layout.ReadPendingMarker()
	if err != nil {
		return err
	}
	if marker == nil {
		return nil
	}
	current, err := b.Layout.CurrentVersion()
	if err != nil {
		return err
	}
	log.Printf("boot-confirm: phase=%s candidate=%s previous=%s current=%s boot_attempts=%d", marker.Phase, marker.CandidateVersion, marker.PreviousVersion, current, marker.BootAttempts)

	switch marker.Phase {
	case PhaseAwaitingBootConfirmation:
		return b.runAwaiting(ctx, *marker, current)
	case PhaseRollbackInProgress:
		return b.runRollback(ctx, *marker, current)
	case PhaseRecoveryFailed:
		log.Printf("mupibox-boot-confirm: phase is recovery_failed, no automatic action (see %s)", b.Layout.lastBootConfirmPath())
		return nil
	default:
		return fmt.Errorf("unknown pending marker phase %q", marker.Phase)
	}
}

func (b *BootConfirm) runAwaiting(ctx context.Context, marker PendingMarker, current string) error {
	switch current {
	case marker.CandidateVersion:
		// normal case, fall through to the health evaluation below.
	case marker.PreviousVersion:
		// Activate(candidate) never became durable -- nothing to confirm
		// or roll back, current is already the safe, previously-active
		// version. Safe to just clean up.
		return b.Layout.DeletePendingMarker()
	default:
		return b.writeInconsistent(marker, current)
	}

	marker, err := b.Layout.IncrementBootAttempts(marker)
	if err != nil {
		return err
	}

	if b.healthy(ctx) {
		if err := b.Layout.WriteConfirmedVersion(marker.CandidateVersion); err != nil {
			return err
		}
		if err := b.Layout.WriteLastBootConfirm(BootConfirmResult{Result: "confirmed", CandidateVersion: marker.CandidateVersion}); err != nil {
			return err
		}
		if err := b.Layout.DeletePendingMarker(); err != nil {
			return err
		}
		b.writeConfirmedUpdateStatus(marker.CandidateVersion)
		b.triggerDependencySync(ctx)
		// INST-002: best-effort disk-space cleanup, only now that the
		// system is fully confirmed and stable again (pending.json gone,
		// confirmed-version written). See prune.go's package doc for the
		// full safety contract -- deliberately not also hooked into the
		// rollback success path in runRollback below, to keep this
		// isolated to the one scenario it was asked for; a release kept
		// around after a rollback still gets pruned on the next confirmed
		// update.
		b.Layout.PruneOldReleases()
		b.Layout.PruneUpdateBackups(b.BackupRoot, KeepUpdateBackups)
		return nil
	}

	// Unhealthy. A single failed evaluation could be a transient,
	// Pi-3-slow-boot fluke rather than a genuinely broken release -- give
	// the candidate one more real boot before giving up, instead of
	// rolling back after its very first attempt. Only the boot that
	// exhausts maxAwaitingBootAttempts escalates to rollback.
	if marker.BootAttempts < maxAwaitingBootAttempts {
		if err := b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "retry_scheduled", CandidateVersion: marker.CandidateVersion,
			Reason: fmt.Sprintf("boot attempt %d/%d unhealthy, rebooting for another try", marker.BootAttempts, maxAwaitingBootAttempts),
		}); err != nil {
			return err
		}
		if b.System != nil {
			if err := b.System.Reboot(ctx); err != nil {
				log.Printf("WARNING: triggering retry reboot failed: %v", err)
			}
		}
		return nil
	}

	marker, err = b.Layout.TransitionPhase(marker, PhaseRollbackInProgress)
	if err != nil {
		return err
	}
	// The health loop can use most of this run (the unit's TimeoutStartSec
	// equals runTimeout). A rollback that systemd cuts off after stopping
	// the services leaves the box without backend and with nothing left to
	// reboot it. Start the rollback here only with enough time left;
	// otherwise reboot now: rollback_in_progress is durable and the next
	// boot runs it from the top with its full budget.
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < b.RollbackMinBudget {
		if err := b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "rollback_scheduled", CandidateVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
			Reason: fmt.Sprintf("candidate unhealthy after %d boots; rolling back on the next boot (%s left in this run)", maxAwaitingBootAttempts, time.Until(deadline).Round(time.Second)),
		}); err != nil {
			return err
		}
		if b.System != nil {
			rebootCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackRebootTimeout)
			defer cancel()
			if err := b.System.Reboot(rebootCtx); err != nil {
				log.Printf("WARNING: triggering rollback reboot failed: %v", err)
			}
		}
		return nil
	}
	return b.runRollback(ctx, marker, current)
}

func (b *BootConfirm) writeConfirmedUpdateStatus(version string) {
	if b.Status == nil {
		return
	}
	progress := 100
	if err := b.Status.Write(Status{
		State: StateDone, Stage: StageComplete,
		CurrentVersion: version, TargetVersion: version,
		Channel: VersionChannel(version),
		Message: "update confirmed after reboot", Progress: &progress,
	}); err != nil {
		log.Printf("WARNING: writing confirmed update status failed: %v", err)
	}
}

func (b *BootConfirm) writeRolledBackUpdateStatus(candidate, previous string) {
	if b.Status == nil {
		return
	}
	if err := b.Status.Write(Status{
		State: StateFailed, Stage: StageRollingBack,
		CurrentVersion: previous, TargetVersion: candidate,
		Channel: VersionChannel(candidate),
		Message: "candidate failed boot confirmation and was rolled back",
		Error:   "candidate failed boot confirmation; previous release restored",
	}); err != nil {
		log.Printf("WARNING: writing rollback update status failed: %v", err)
	}
}

// healthy polls Health within HealthTimeout, and re-checks once more
// after HealthSettleDelay to catch a candidate that starts and crashes a
// few seconds later (a single point-in-time check would miss that).
func (b *BootConfirm) healthy(ctx context.Context) bool {
	if b.Health == nil {
		return false
	}
	deadline := time.Now().Add(b.HealthTimeout)
	start := time.Now()
	var lastErr error
	defer func() {
		if lastErr != nil {
			log.Printf("boot-confirm: health check after %s, last error: %v", time.Since(start).Round(time.Second), lastErr)
		}
	}()
	for time.Now().Before(deadline) {
		// Bound the attempt by the remaining budget: a checker that hangs
		// must not consume the time the rollback in this run still needs.
		attemptCtx, cancel := context.WithDeadline(ctx, deadline)
		lastErr = b.Health.Healthy(attemptCtx)
		cancel()
		if lastErr == nil {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(b.HealthSettleDelay):
			}
			if lastErr = b.Health.Healthy(ctx); lastErr == nil {
				log.Printf("boot-confirm: healthy after %s", time.Since(start).Round(time.Second))
				return true
			}
			// fell over again shortly after -- keep polling within budget.
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(b.HealthRetryDelay):
		}
	}
	return false
}

func (b *BootConfirm) writeInconsistent(marker PendingMarker, current string) error {
	return b.Layout.WriteLastBootConfirm(BootConfirmResult{
		Result: "inconsistent",
		Reason: fmt.Sprintf("current version %q matches neither candidate %q nor previous %q", current, marker.CandidateVersion, marker.PreviousVersion),
	})
}

// runRollback performs (or resumes) the rollback to marker.PreviousVersion.
// Every step is individually idempotent, so on any interruption the whole
// sequence is simply re-run from the top the next time this is called --
// no fine-grained "which step completed" state is kept, deliberately (see
// package doc / INST-001 design).
func (b *BootConfirm) runRollback(ctx context.Context, marker PendingMarker, current string) error {
	if current != marker.CandidateVersion && current != marker.PreviousVersion {
		return b.writeInconsistent(marker, current)
	}

	marker, err := b.Layout.IncrementBootAttempts(marker)
	if err != nil {
		return err
	}
	if marker.BootAttempts > maxRollbackBootAttempts {
		if _, err := b.Layout.TransitionPhase(marker, PhaseRecoveryFailed); err != nil {
			return err
		}
		return b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "recovery_failed", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
			Reason: "rollback did not complete within its boot attempt budget",
		})
	}

	if b.Services != nil {
		if err := b.Services.Stop(ctx); err != nil {
			log.Printf("WARNING: stopping release-runtime services during rollback: %v", err)
		}
	}

	if _, err := b.Layout.Activate(marker.PreviousVersion); err != nil {
		return fmt.Errorf("rollback: activate previous version: %w", err)
	}

	previousReleaseDir, err := b.Layout.ReleaseDir(marker.PreviousVersion)
	if err != nil {
		return fmt.Errorf("rollback: %w", err)
	}
	var candidateReleaseDir string
	if marker.CandidateVersion != "" {
		candidateReleaseDir, err = b.Layout.ReleaseDir(marker.CandidateVersion)
		if err != nil {
			return fmt.Errorf("rollback: %w", err)
		}
	}
	targetSet, err := RuntimeFileSetFor(previousReleaseDir)
	if err != nil {
		return fmt.Errorf("rollback: compute previous runtime set: %w", err)
	}
	priorSet, err := RuntimeFileSetFor(candidateReleaseDir)
	if err != nil {
		return fmt.Errorf("rollback: compute candidate runtime set: %w", err)
	}
	if b.System != nil {
		if err := SyncReleaseRuntime(ctx, b.System, b.Layout.systemdUnitDir(), targetSet, priorSet); err != nil {
			return fmt.Errorf("rollback: restore release runtime: %w", err)
		}
	}

	if err := Restore(b.Paths, marker.BackupDir); err != nil {
		return fmt.Errorf("rollback: restore backup: %w", err)
	}

	if err := b.verifyRolledBack(marker.PreviousVersion, previousReleaseDir); err != nil {
		if _, ferr := b.Layout.TransitionPhase(marker, PhaseRecoveryFailed); ferr != nil {
			return ferr
		}
		return b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "recovery_failed", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
			Reason: "post-rollback verification failed: " + err.Error(),
		})
	}

	result := BootConfirmResult{
		Result: "rolled_back", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
		Reason: "candidate did not confirm within its boot attempt budget",
	}
	if err := b.Layout.WriteLastBootConfirm(result); err != nil {
		return err
	}
	if err := b.Layout.WriteConfirmedVersion(marker.PreviousVersion); err != nil {
		return err
	}
	if err := b.Layout.DeletePendingMarker(); err != nil {
		return err
	}
	b.writeRolledBackUpdateStatus(marker.CandidateVersion, marker.PreviousVersion)

	result.RebootStatus = b.rebootOrFallback(ctx)
	_ = b.Layout.WriteLastBootConfirm(result) // best effort; core recovery is already durable at this point
	return nil
}

// verifyRolledBack is the last gate before pending.json is deleted: a
// lightweight, file-level sanity check (not a live health poll -- rollback
// deliberately never restarts services live, see package doc) that the
// rollback actually produced a coherent state.
func (b *BootConfirm) verifyRolledBack(previousVersion, previousReleaseDir string) error {
	current, err := b.Layout.CurrentVersion()
	if err != nil {
		return err
	}
	if current != previousVersion {
		return fmt.Errorf("current version is %q, expected %q", current, previousVersion)
	}
	if info, err := os.Stat(previousReleaseDir); err != nil || !info.IsDir() {
		return fmt.Errorf("previous release directory missing or not a directory: %s", previousReleaseDir)
	}
	if b.Paths.Database != "" {
		info, err := os.Stat(b.Paths.Database)
		if err != nil {
			return fmt.Errorf("restored database missing: %w", err)
		}
		if info.Size() == 0 {
			return fmt.Errorf("restored database is empty")
		}
	}
	return nil
}

// rebootOrFallback triggers the confirmed-good reboot with a small bounded
// retry; if it still fails, it is safe (unlike the original candidate) to
// just start the previous, now fully-restored version's services live
// instead of leaving the box stopped -- current/runtime/DB are already
// verified consistent at this point. Returns a short status string for
// diagnostics.
func (b *BootConfirm) rebootOrFallback(ctx context.Context) string {
	if b.System == nil {
		return "skipped_no_system_manager"
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if lastErr = b.System.Reboot(ctx); lastErr == nil {
			return "ok"
		}
		if attempt == 2 {
			break // last attempt already made, no point waiting further
		}
		select {
		case <-ctx.Done():
			lastErr = ctx.Err()
			return b.giveUpOnReboot(lastErr)
		case <-time.After(b.RebootRetryDelay):
		}
	}
	return b.giveUpOnReboot(lastErr)
}

// giveUpOnReboot is reached only once every retry has failed. current/
// runtime/DB are already verified consistent at this point (see
// verifyRolledBack), so it is safe -- unlike the original failing
// candidate -- to just bring the previous version up live instead of
// leaving the box with every service stopped.
func (b *BootConfirm) giveUpOnReboot(lastErr error) string {
	log.Printf("WARNING: reboot command failed after retries (%v); starting previous version's services live instead", lastErr)
	if b.Services != nil {
		if err := b.Services.Start(context.Background()); err != nil {
			log.Printf("WARNING: starting previous version's services after failed reboot: %v", err)
		}
	}
	return "failed_after_retries_services_restarted_live: " + lastErr.Error()
}

// triggerDependencySync fires the best-effort, network-dependent runtime-
// dependency sync for the now-confirmed version. Deliberately fire-and-
// forget (--no-block) and only ever called AFTER pending.json has already
// been deleted: its success or failure can no longer influence any
// rollback decision, matching the "recovery path never depends on
// apt/network" requirement.
func (b *BootConfirm) triggerDependencySync(ctx context.Context) {
	if b.System == nil {
		return
	}
	type noBlockStarter interface {
		StartNoBlock(ctx context.Context, unit string) error
	}
	starter, ok := b.System.(noBlockStarter)
	if !ok {
		return
	}
	if err := starter.StartNoBlock(ctx, "mupibox-runtime-dependencies-sync.service"); err != nil {
		log.Printf("WARNING: trigger runtime-dependencies sync: %v", err)
	}
}
