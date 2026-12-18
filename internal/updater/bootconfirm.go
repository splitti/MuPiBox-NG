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
//   - A rollback records its intent (phase rollback_in_progress) before it
//     changes anything, and RestoredAt once the backup is back and
//     verified. Every step before RestoredAt is repeated from the top on
//     the next attempt; after it, a run only health-checks the previous
//     release and closes the cycle, so newer data is never overwritten by
//     a second restore. Attempts are bounded (maxRollbackBootAttempts).
//
// Every mutation of these files goes through durableWriteFile/
// durableRemoveFile (temp file + fsync + rename + directory fsync, or
// remove + directory fsync) -- there is deliberately no second, weaker
// write path anywhere in this file.
package updater

import (
	"context"
	"encoding/json"
	"errors"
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
	// RestoredAt is set once a rollback has restored the backup and checked
	// it against the backup, before any service runs on the restored data.
	// A later attempt then finishes the rollback without restoring again,
	// which would discard what the previous release has written since.
	// Optional: markers of earlier releases do not have it.
	RestoredAt string `json:"restored_at,omitempty"`
	// RestoredUnverified says why the integrity of the restored database could
	// not be determined (see CheckRestorable). The rollback then never ends as
	// a plain "rolled_back", also after the reboot. Optional like RestoredAt.
	RestoredUnverified string `json:"restored_unverified,omitempty"`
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
	return writeMarkerFile(l.pendingMarkerPath(), data, 0640)
}

// writeMarkerFile is the marker's durable write; a test seam for write
// failures (the tests run as root, so permissions cannot simulate them).
var writeMarkerFile = durableWriteFile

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

// MarkRestored durably records that the backup has been restored and
// compared with the original (see PendingMarker.RestoredAt and
// RestoredUnverified).
func (l Layout) MarkRestored(m PendingMarker, unverified string) (PendingMarker, error) {
	m.RestoredAt = time.Now().UTC().Format(time.RFC3339Nano)
	m.RestoredUnverified = unverified
	if err := l.writePendingMarker(m); err != nil {
		return m, err
	}
	return m, nil
}

// stopAttempts and stopRetryDelay bound how often a rollback tries to stop
// the services before it gives up on restoring in this attempt.
const stopAttempts = 3

var stopRetryDelay = 2 * time.Second

// stopForRestore stops the services before persistent data is replaced. A
// failed stop is retried a fixed number of times; the restore never runs
// while a user of the database might still be running.
func stopForRestore(ctx context.Context, services ServiceController) error {
	if services == nil {
		return nil
	}
	var err error
	for attempt := 1; attempt <= stopAttempts; attempt++ {
		if err = services.Stop(ctx); err == nil {
			return nil
		}
		if attempt == stopAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (%v)", err, ctx.Err())
		case <-time.After(stopRetryDelay):
		}
	}
	return fmt.Errorf("services still not stopped after %d attempts: %w", stopAttempts, err)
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
	// confirmed | retry_scheduled | rollback_scheduled | rollback_restored |
	// rollback_retry_scheduled | rollback_waiting | rolled_back |
	// rolled_back_unhealthy | rolled_back_unverified | inconsistent |
	// marker_unreadable | recovery_failed
	Result           string `json:"result"`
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

// BootConfirmShutdownReserve is the time between the end of a boot-confirm
// run (its context deadline) and systemd's TimeoutStartSec. A run cut off at
// its deadline still records its result, requests the reboot
// (rollbackRebootTimeout) and, if that fails, starts the services
// (serviceStartTimeout) before systemd would kill it. The unit's
// TimeoutStartSec must equal the run timeout plus this reserve.
const BootConfirmShutdownReserve = 30 * time.Second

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
		// No guessing on an unreadable marker: it stays in place for
		// diagnosis (and keeps new updates blocked), nothing is changed and
		// no reboot is requested, so it cannot cause a reboot loop.
		if werr := b.Layout.WriteLastBootConfirm(BootConfirmResult{Result: "marker_unreadable", Reason: err.Error()}); werr != nil {
			log.Printf("WARNING: recording unreadable marker failed: %v", werr)
		}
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
		// The candidate is not active. Either its activation never became
		// durable (the candidate may still have run and written its data
		// before the power cut), or an earlier release's live rollback was
		// interrupted after re-activating the previous release but before
		// the backup was back. The previous release is running by now: if
		// it is healthy, the data is compatible and kept; if it is not (for
		// example it refuses a newer database schema), the backup is
		// restored instead of closing the cycle on an unusable box.
		if b.healthy(ctx) {
			return b.Layout.DeletePendingMarker()
		}
		marker, err := b.Layout.TransitionPhase(marker, PhaseRollbackInProgress)
		if err != nil {
			return err
		}
		return b.rollbackNowOrNextBoot(ctx, marker, current, "previous release unhealthy with the current data")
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
	return b.rollbackNowOrNextBoot(ctx, marker, current, fmt.Sprintf("candidate unhealthy after %d boots", maxAwaitingBootAttempts))
}

// rollbackNowOrNextBoot starts the rollback in this run only with enough
// time left. The health loop can use most of this run (TimeoutStartSec is
// runTimeout plus a reserve). A rollback that systemd cuts off after
// stopping the services leaves the box without backend; rollback_in_progress
// is durable, so the next boot runs it from the top with its full budget.
func (b *BootConfirm) rollbackNowOrNextBoot(ctx context.Context, marker PendingMarker, current, why string) error {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < b.RollbackMinBudget {
		if err := b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "rollback_scheduled", CandidateVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
			Reason: fmt.Sprintf("%s; rolling back on the next boot (%s left in this run)", why, time.Until(deadline).Round(time.Second)),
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

func (b *BootConfirm) writeRolledBackUpdateStatus(candidate, previous, result string) {
	if b.Status == nil {
		return
	}
	// The admin page recognizes the message; every other outcome gets its own
	// message, so it is not shown as a clean rollback.
	message, errText := "candidate failed boot confirmation and was rolled back", "candidate failed boot confirmation; previous release restored"
	switch result {
	case "rolled_back_unhealthy":
		message = "candidate was rolled back, but " + previous + " is not healthy either"
		errText = "pre-update state restored, but " + previous + " does not pass its health check"
	case "rolled_back_unverified":
		message = "candidate was rolled back, but the integrity of the restored database is unknown"
		errText = previous + " is active again with the database from before the update, but the integrity of that database could not be checked"
	}
	if err := b.Status.Write(Status{
		State: StateFailed, Stage: StageRollingBack,
		CurrentVersion: previous, TargetVersion: candidate,
		Channel: VersionChannel(candidate),
		Message: message,
		Error:   errText,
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
// Every step is idempotent, so an interrupted attempt is repeated from the
// top on the next boot. The one recorded checkpoint is RestoredAt: once the
// backup is back and verified, a later attempt only closes the cycle and
// never restores again over data the previous release has written since.
//
// Nothing is changed before the backup is known to be restorable, and the
// backup is never restored while a service may still be running. A failed
// attempt after the services were stopped requests a reboot (bounded by
// maxRollbackBootAttempts), so the box is not left without its backend.
func (b *BootConfirm) runRollback(ctx context.Context, marker PendingMarker, current string) error {
	if current != marker.CandidateVersion && current != marker.PreviousVersion {
		return b.writeInconsistent(marker, current)
	}

	if marker.RestoredAt != "" && current == marker.PreviousVersion {
		// Closing a restored rollback changes nothing and never reboots, so
		// it does not count against the attempt budget.
		return b.finishRestoredRollback(ctx, marker)
	}
	marker, err := b.Layout.IncrementBootAttempts(marker)
	if err != nil {
		return err
	}
	if marker.BootAttempts > maxRollbackBootAttempts {
		return b.failRecovery(marker, "rollback did not complete within its boot attempt budget")
	}

	// The candidate ships the check this boot confirmation expects; the
	// previous release may have it as well.
	var checkers []string
	for _, version := range []string{marker.CandidateVersion, marker.PreviousVersion} {
		if dir, err := b.Layout.ReleaseDir(version); err == nil {
			checkers = append(checkers, dir)
		}
	}
	unverified, err := CheckRestorable(ctx, b.Paths, marker.BackupDir, checkers...)
	if err != nil {
		if errors.Is(err, ErrBackupUnusable) {
			// Retrying cannot repair the backup. Nothing has been changed:
			// the active release keeps its own data.
			return b.failRecovery(marker, "rollback impossible: "+err.Error())
		}
		// For example a full card or a read error: nothing has been changed
		// and nothing is known to be damaged. The next boot tries again
		// (bounded).
		if werr := b.Layout.WriteLastBootConfirm(BootConfirmResult{
			Result: "rollback_waiting", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
			Reason: err.Error(),
		}); werr != nil {
			log.Printf("WARNING: recording waiting rollback failed: %v", werr)
		}
		return fmt.Errorf("rollback: %w", err)
	}

	if err := stopForRestore(ctx, b.Services); err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("stop services: %w", err))
	}
	if _, err := b.Layout.Activate(marker.PreviousVersion); err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("activate previous version: %w", err))
	}

	previousReleaseDir, err := b.Layout.ReleaseDir(marker.PreviousVersion)
	if err != nil {
		return b.retryRollbackLater(ctx, marker, err)
	}
	var candidateReleaseDir string
	if marker.CandidateVersion != "" {
		candidateReleaseDir, err = b.Layout.ReleaseDir(marker.CandidateVersion)
		if err != nil {
			return b.retryRollbackLater(ctx, marker, err)
		}
	}
	targetSet, err := RuntimeFileSetFor(previousReleaseDir)
	if err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("compute previous runtime set: %w", err))
	}
	priorSet, err := RuntimeFileSetFor(candidateReleaseDir)
	if err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("compute candidate runtime set: %w", err))
	}
	if b.System != nil {
		if err := SyncReleaseRuntime(ctx, b.System, b.Layout.systemdUnitDir(), targetSet, priorSet); err != nil {
			return b.retryRollbackLater(ctx, marker, fmt.Errorf("restore release runtime: %w", err))
		}
	}

	if err := restoreBackup(b.Paths, marker.BackupDir); err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("restore backup: %w", err))
	}
	if err := VerifyRestored(b.Paths, marker.BackupDir); err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("verify restored backup: %w", err))
	}
	if marker, err = b.Layout.MarkRestored(marker, unverified); err != nil {
		return b.retryRollbackLater(ctx, marker, fmt.Errorf("record restored backup: %w", err))
	}

	if err := b.verifyRolledBack(marker.PreviousVersion, previousReleaseDir); err != nil {
		return b.failRecovery(marker, "post-rollback verification failed: "+err.Error())
	}

	// The cycle stays open across the reboot: the next boot's run checks
	// that the previous release actually works on the restored data before
	// it closes the cycle (finishRestoredRollback).
	result := BootConfirmResult{
		Result: "rollback_restored", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
		Reason: "backup restored and verified; the previous release is checked after the reboot",
	}
	if unverified != "" {
		result.Reason = "backup restored, but " + unverified + "; the previous release is checked after the reboot"
	}
	_ = b.Layout.WriteLastBootConfirm(result)
	rebootCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackRebootTimeout)
	defer cancel()
	result.RebootStatus = b.rebootOrFallback(rebootCtx)
	if result.RebootStatus != "ok" {
		// No reboot: the services run live on the verified files (see
		// giveUpOnReboot). Close now, so the box does not keep new updates
		// blocked until someone restarts it.
		if b.System == nil {
			b.startServicesBestEffort(ctx)
		}
		result.Result, result.Reason = "rolled_back", "candidate did not confirm within its boot attempt budget"
		if marker.RestoredUnverified != "" {
			result.Result = "rolled_back_unverified"
			result.Reason += "; " + marker.RestoredUnverified
		}
		return b.closeRolledBack(marker, result)
	}
	_ = b.Layout.WriteLastBootConfirm(result) // best effort; the marker carries the recovery state
	return nil
}

// closeRolledBack records a completed rollback and closes the cycle.
func (b *BootConfirm) closeRolledBack(marker PendingMarker, result BootConfirmResult) error {
	if err := b.Layout.WriteLastBootConfirm(result); err != nil {
		return err
	}
	if err := b.Layout.WriteConfirmedVersion(marker.PreviousVersion); err != nil {
		return err
	}
	if err := b.Layout.DeletePendingMarker(); err != nil {
		return err
	}
	b.writeRolledBackUpdateStatus(marker.CandidateVersion, marker.PreviousVersion, result.Result)
	return nil
}

// finishRestoredRollback closes a rollback whose restore already completed
// and was verified (RestoredAt): the boot after a boot rollback, a live
// rollback whose previous release did not come up, or a run cut off right
// after the restore. The previous release runs on the restored data by now,
// so nothing is stopped, restored again or rebooted; restoring again would
// discard what it has written since.
//
// Its health decides the result: rolled_back (it works) or
// rolled_back_unhealthy (the pre-update state is back, but it does not
// answer either). rolled_back_unverified means it works, but nobody could
// tell whether the restored database is intact. All of them close the cycle:
// retrying cannot do better than the pre-update state, and an open cycle
// would block the update that fixes the problem.
func (b *BootConfirm) finishRestoredRollback(ctx context.Context, marker PendingMarker) error {
	previousReleaseDir, err := b.Layout.ReleaseDir(marker.PreviousVersion)
	if err != nil {
		return b.failRecovery(marker, "post-rollback verification failed: "+err.Error())
	}
	if err := b.verifyRolledBack(marker.PreviousVersion, previousReleaseDir); err != nil {
		return b.failRecovery(marker, "post-rollback verification failed: "+err.Error())
	}
	result := BootConfirmResult{
		Result: "rolled_back", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
		Reason: "previous release healthy on the restored data", RebootStatus: "not_needed",
	}
	if marker.RestoredUnverified != "" {
		result.Result = "rolled_back_unverified"
		result.Reason = "previous release healthy, but " + marker.RestoredUnverified
	}
	if !b.healthy(ctx) {
		result.Result = "rolled_back_unhealthy"
		result.Reason = "pre-update state restored, but the previous release is not healthy"
		if marker.RestoredUnverified != "" {
			result.Reason += "; " + marker.RestoredUnverified
		}
	}
	return b.closeRolledBack(marker, result)
}

// failRecovery moves the cycle to the terminal recovery_failed phase: no
// further automatic action, new updates stay blocked, and the reason is
// kept in last-boot-confirm.json for diagnosis.
func (b *BootConfirm) failRecovery(marker PendingMarker, reason string) error {
	if _, err := b.Layout.TransitionPhase(marker, PhaseRecoveryFailed); err != nil {
		return err
	}
	return b.Layout.WriteLastBootConfirm(BootConfirmResult{
		Result: "recovery_failed", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
		Reason: reason,
	})
}

// retryRollbackLater handles a failed attempt after the services may have
// been stopped. With attempts left it reboots, and the next boot repeats
// the rollback from the top. The last attempt ends in recovery_failed and
// starts the services again, so the box keeps a running backend where the
// data allows it (a release refuses a database schema newer than its own).
func (b *BootConfirm) retryRollbackLater(ctx context.Context, marker PendingMarker, cause error) error {
	if marker.BootAttempts >= maxRollbackBootAttempts {
		if err := b.failRecovery(marker, "rollback did not complete within its boot attempt budget: "+cause.Error()); err != nil {
			log.Printf("WARNING: recording recovery_failed failed: %v", err)
		}
		b.startServicesBestEffort(ctx)
		return fmt.Errorf("rollback: %w", cause)
	}
	result := BootConfirmResult{
		Result: "rollback_retry_scheduled", FromVersion: marker.CandidateVersion, ToVersion: marker.PreviousVersion,
		Reason: fmt.Sprintf("rollback attempt %d/%d failed: %v", marker.BootAttempts, maxRollbackBootAttempts, cause),
	}
	_ = b.Layout.WriteLastBootConfirm(result)
	rebootCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackRebootTimeout)
	defer cancel()
	result.RebootStatus = b.rebootOrFallback(rebootCtx)
	_ = b.Layout.WriteLastBootConfirm(result)
	return fmt.Errorf("rollback attempt %d/%d failed, retrying after reboot: %w", marker.BootAttempts, maxRollbackBootAttempts, cause)
}

// serviceStartTimeout bounds a best-effort service start on a recovery
// path. The run context may be used up by then, and systemd keeps running
// a start job even if this client gives up waiting.
const serviceStartTimeout = 10 * time.Second

func (b *BootConfirm) startServicesBestEffort(ctx context.Context) {
	if b.Services == nil {
		return
	}
	startCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serviceStartTimeout)
	defer cancel()
	if err := b.Services.Start(startCtx); err != nil {
		log.Printf("WARNING: starting services after a failed rollback attempt: %v", err)
	}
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

// giveUpOnReboot is reached only once every retry has failed. The services
// are brought up live instead of leaving the box with every service
// stopped. After a completed restore, current/runtime/DB are verified
// consistent (see verifyRolledBack). After a failed attempt
// (retryRollbackLater) the data may still be the candidate's: a release
// refuses a database schema newer than its own before writing anything
// (store.ErrSchemaTooNew), and the durable marker makes the next boot
// resume the rollback.
func (b *BootConfirm) giveUpOnReboot(lastErr error) string {
	log.Printf("WARNING: reboot command failed after retries (%v); starting the services live instead", lastErr)
	b.startServicesBestEffort(context.Background())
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
