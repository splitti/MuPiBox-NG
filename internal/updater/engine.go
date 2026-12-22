package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ServiceController stops/starts the services an activation must restart.
// A real implementation (SystemctlServices, below) shells out to
// systemctl and is only ever used by the root-invoked cmd/mupibox-updater
// binary -- never by the unprivileged mupibox-ng process. Tests supply a
// fake so the engine's orchestration logic is fully covered without
// systemd, root, or real services.
type ServiceController interface {
	Stop(ctx context.Context) error
	Start(ctx context.Context) error
}

// HealthChecker confirms the newly-activated release actually came up.
// A real implementation polls /api/health; tests supply a fake.
type HealthChecker interface {
	Healthy(ctx context.Context) error
}

// ManifestFetcher retrieves and parses a manifest from a source string
// (an https:// URL in production, a file:// path for local/dev testing --
// this round's owner instruction). Kept as an interface (not hardcoded
// http.Get) purely so tests can serve a fixed manifest without a real
// server; DefaultManifestFetcher is the real implementation.
type ManifestFetcher func(ctx context.Context, source string) (*Manifest, error)

func DefaultManifestFetcher(ctx context.Context, source string) (*Manifest, error) {
	tmp, err := os.CreateTemp("", "mupibox-manifest-*.json")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)
	if err := Download(ctx, source, tmpPath); err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}

	// Public MuPiBox manifests are authenticated in addition to HTTPS.
	// A compromised download host can therefore not publish an arbitrary
	// artifact + matching SHA256 without the offline publisher key.
	if _, err := verifySourceSignature(ctx, source, data); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	return ParseManifest(data)
}

// Engine ties the pieces (manifest, download/verify, layout, backup,
// status) into the one shared Check/Install flow every frontend (Admin
// UI, mupi-update, the fresh installer) calls -- ROADMAP.md §41.3's
// "critical architecture requirement", see the package doc comment for
// why the privileged parts (ServiceController) are injected rather than
// performed directly here.
type Engine struct {
	Layout     Layout
	Paths      PersistentPaths
	BackupRoot string
	Status     *StatusStore
	Services   ServiceController
	Health     HealthChecker
	// System performs the systemd/reboot operations INST-001's boot
	// confirmation needs beyond Services' Stop/Start (release-runtime
	// sync, the confirmed-update reboot). Nil is safe -- Install simply
	// skips the runtime sync and reboot trigger, matching this field's
	// optional-dependency treatment throughout the package (see
	// restartBestEffort).
	System        SystemManager
	FetchManifest ManifestFetcher
	// HostSync runs the activated release's host preparation
	// (scripts/sync-runtime-systemd.sh --reboot-pending: groups,
	// directories, masks, enabled units) before the confirmation reboot.
	// Nil skips it; a failure is a warning, boot confirmation decides.
	HostSync func(ctx context.Context, releaseDir string) error
	// Log receives one line per stage/state change for the persistent
	// update log. Nil disables it.
	Log io.Writer

	logMu   sync.Mutex
	lastLog string
}

func New(layout Layout, paths PersistentPaths, backupRoot string, status *StatusStore, services ServiceController, health HealthChecker, system SystemManager) *Engine {
	return &Engine{
		Layout: layout, Paths: paths, BackupRoot: backupRoot, Status: status,
		Services: services, Health: health, System: system, FetchManifest: DefaultManifestFetcher,
	}
}

func (e *Engine) writeStatus(state State, stage Stage, target string, channel Channel, message string, errMsg string) {
	e.writeStatusProgress(state, stage, target, channel, message, errMsg, nil)
}

func (e *Engine) writeStatusProgress(state State, stage Stage, target string, channel Channel, message string, errMsg string, progress *int) {
	e.logStage(state, stage, message, errMsg)
	if e.Status == nil {
		return
	}
	current, _ := e.Layout.CurrentVersion()
	_ = e.Status.Write(Status{
		State: state, Stage: stage, CurrentVersion: current, TargetVersion: target,
		Channel: channel, Message: message, Progress: progress, Error: errMsg,
	})
}

// logStage writes a line when the stage, state or error changes (not for
// every download percent).
func (e *Engine) logStage(state State, stage Stage, message, errMsg string) {
	if e.Log == nil {
		return
	}
	key := string(state) + "|" + string(stage) + "|" + errMsg
	e.logMu.Lock()
	defer e.logMu.Unlock()
	if key == e.lastLog {
		return
	}
	e.lastLog = key
	line := fmt.Sprintf("%s update: %s (%s) %s", time.Now().Format(time.RFC3339), stage, state, message)
	if errMsg != "" {
		line += " ERROR: " + errMsg
	}
	fmt.Fprintln(e.Log, line)
}

// Check resolves what's available on a channel without installing
// anything or requiring any privilege -- safe to call from the
// unprivileged mupibox-ng Admin API directly.
func (e *Engine) Check(ctx context.Context, manifestSource string, channel Channel) (release *Release, updateAvailable bool, err error) {
	manifest, err := e.fetcher()(ctx, manifestSource)
	if err != nil {
		return nil, false, err
	}
	resolvedChannel, rel, ok := manifest.ResolveSelection(channel)
	if !ok {
		return nil, false, nil
	}
	current, _ := e.Layout.CurrentVersion()
	if current == "" {
		return rel, true, nil
	}
	// Development/test boxes sometimes run a modified build from a directory
	// like 0.2.0-alpha.60-test-device-plugin-exit-test whose VERSION file still
	// identifies the upstream alpha.60 base. Comparing the directory suffix
	// against alpha.61 incorrectly declares alpha.61 older (an alphanumeric
	// prerelease identifier outranks a numeric one). Use the VERSION marker
	// for update *eligibility* only, and only when the directory has an extra
	// suffix after that exact base version. Do NOT change CurrentVersion():
	// activation and rollback must retain the actual release directory name.
	comparisonVersion := current
	if raw, readErr := os.ReadFile(filepath.Join(e.Layout.CurrentLink(), "VERSION")); readErr == nil {
		base := strings.TrimSpace(string(raw))
		if len(base) <= 64 && len(base) > 0 && strings.HasPrefix(current, base+"-") {
			comparisonVersion = base
		}
	}
	if channel == ChannelAuto {
		currentChannel := VersionChannel(comparisonVersion)
		if channelMaturity(resolvedChannel) < channelMaturity(currentChannel) {
			return rel, false, nil
		}
	}
	// Never offer a downgrade as an update (audit E4). A more mature channel
	// still wins the Auto *selection* above, but a box that already runs a
	// newer build (e.g. 1.1.0-alpha.1 after switching back to Auto while
	// Stable is 1.0.0) is not moved backwards onto an older database
	// schema. Going back stays an explicit version-history choice.
	return rel, CompareVersions(rel.Version, comparisonVersion) > 0, nil
}

func (e *Engine) fetcher() ManifestFetcher {
	if e.FetchManifest != nil {
		return e.FetchManifest
	}
	return DefaultManifestFetcher
}

func resolveReleasePayload(stagingDir, expectedVersion string) (string, error) {
	if _, err := os.Stat(filepath.Join(stagingDir, "VERSION")); err == nil {
		if err := validateReleasePayload(stagingDir, expectedVersion); err != nil {
			return "", err
		}
		return stagingDir, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("inspect staged VERSION: %w", err)
	}

	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return "", fmt.Errorf("list staged release: %w", err)
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return "", fmt.Errorf("release archive must contain one payload root or a direct VERSION file")
	}
	payloadDir := filepath.Join(stagingDir, entries[0].Name())
	if err := validateReleasePayload(payloadDir, expectedVersion); err != nil {
		return "", err
	}
	return payloadDir, nil
}

func validateReleasePayload(payloadDir, expectedVersion string) error {
	raw, err := os.ReadFile(filepath.Join(payloadDir, "VERSION"))
	if err != nil {
		return fmt.Errorf("release payload missing VERSION: %w", err)
	}
	version := strings.TrimSpace(string(raw))
	if version != expectedVersion {
		return fmt.Errorf("release payload VERSION %q does not match manifest version %q", version, expectedVersion)
	}
	for _, rel := range []string{
		"bin/mupibox",
		"bin/mupibox-system-agent",
		"bin/mupibox-updater",
		"bin/mupi-update",
	} {
		info, err := os.Stat(filepath.Join(payloadDir, rel))
		if err != nil {
			return fmt.Errorf("release payload missing %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("release payload %s is not a regular file", rel)
		}
	}
	return nil
}

// Install performs the full staged install/update for a specific release
// (the caller -- Admin UI or mupi-update -- already chose it, typically
// via Check). Requires root-capable Services/Health implementations in
// production; see cmd/mupibox-updater, the only thing that ever calls
// this with real (non-fake) ones.
func (e *Engine) Install(ctx context.Context, channel Channel, release *Release) error {
	if release == nil {
		return fmt.Errorf("no release to install")
	}
	if err := e.Layout.EnsureRoot(); err != nil {
		return e.fail(release, channel, StagePreparing, err)
	}
	// A still-open update/rollback cycle (see bootconfirm.go) has not yet
	// established which version is genuinely confirmed; starting another
	// one on top would make PreviousVersion ambiguous (roll back to the
	// unconfirmed candidate, or to whatever was active before it?). Kept
	// deliberately simple: no update chains while unconfirmed.
	if marker, markerErr := e.Layout.ReadPendingMarker(); markerErr != nil {
		return e.fail(release, channel, StagePreparing, fmt.Errorf("inspect pending update state: %w", markerErr))
	} else if marker != nil {
		return e.fail(release, channel, StagePreparing, fmt.Errorf(
			"an update to %s is still awaiting boot confirmation (phase %s); reboot to confirm or roll it back first",
			marker.CandidateVersion, marker.Phase))
	}
	if err := e.checkUpdateSpace(); err != nil {
		return e.fail(release, channel, StagePreparing, err)
	}

	e.writeStatus(StateRunning, StageDownloading, release.Version, channel, "downloading "+release.Artifact, "")
	staging, err := e.Layout.StagingDir(release.Version)
	if err != nil {
		return e.fail(release, channel, StageDownloading, err)
	}
	archivePath := staging + ".tar.gz"
	// Registered before the download: an interrupted transfer must not
	// leave a partial archive of up to maxArtifactBytes on the card, where
	// nothing else would ever remove it (the next attempt truncates it only
	// for the same version).
	defer os.Remove(archivePath)
	lastProgress := -1
	if err := DownloadWithProgress(ctx, release.ArtifactURL, archivePath, func(copied, total int64) {
		if total <= 0 {
			return
		}
		progress := int(copied * 100 / total)
		if progress > 100 {
			progress = 100
		}
		if progress == lastProgress {
			return
		}
		lastProgress = progress
		e.writeStatusProgress(StateRunning, StageDownloading, release.Version, channel, "downloading "+release.Artifact, "", &progress)
	}); err != nil {
		return e.fail(release, channel, StageDownloading, err)
	}

	e.writeStatus(StateRunning, StageVerifying, release.Version, channel, "verifying checksum", "")
	if err := VerifySHA256(archivePath, release.SHA256); err != nil {
		return e.fail(release, channel, StageVerifying, err)
	}

	e.writeStatus(StateRunning, StageStaging, release.Version, channel, "extracting release", "")
	if err := os.RemoveAll(staging); err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	if err := ExtractTarGz(archivePath, staging); err != nil {
		// Do not leave a half-extracted tree behind on a nearly full card.
		_ = os.RemoveAll(staging)
		return e.fail(release, channel, StageStaging, err)
	}
	payloadDir, err := resolveReleasePayload(staging, release.Version)
	if err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	releaseDir, err := e.Layout.ReleaseDir(release.Version)
	if err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	if err := os.RemoveAll(releaseDir); err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	if err := os.MkdirAll(filepath.Dir(releaseDir), 0755); err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	if err := os.Rename(payloadDir, releaseDir); err != nil {
		return e.fail(release, channel, StageStaging, err)
	}
	if payloadDir != staging {
		_ = os.RemoveAll(staging)
	}

	// INST-001: the recovery bootstrap (boot-confirm binary + its unit)
	// must be durable at its stable path BEFORE any transactional update
	// state exists, so a later rollback can run it regardless of which
	// release CurrentLink ends up pointing at -- including one that
	// predates this mechanism entirely. Failing here aborts with no
	// side effects: nothing has stopped a service, taken a backup, or
	// touched CurrentLink yet.
	e.writeStatus(StateRunning, StageRecoveryBootstrap, release.Version, channel, "installing recovery bootstrap", "")
	if err := e.Layout.InstallRecoveryBootstrap(releaseDir, release.Version); err != nil {
		return e.fail(release, channel, StageRecoveryBootstrap, err)
	}
	// Unlike every other release-runtime unit (already enabled once by
	// the original installer, merely overwritten in place on later
	// syncs), the recovery unit may be introduced for the very first
	// time right here -- it has no earlier enablement to rely on.
	// systemctl enable on an already-enabled unit is an idempotent no-op,
	// so this runs unconditionally, every update, not just the first.
	if e.System != nil {
		if err := e.System.Enable(ctx, recoveryUnitName); err != nil {
			return e.fail(release, channel, StageRecoveryBootstrap, fmt.Errorf("enable recovery unit: %w", err))
		}
	}

	e.writeStatus(StateRunning, StageBackingUp, release.Version, channel, "backing up persistent state", "")
	if e.Services != nil {
		if err := e.Services.Stop(ctx); err != nil {
			// A listener may already be stopped while another unit's stop
			// fails. Restore services/listeners even on this early failure.
			e.restartBestEffort(ctx)
			return e.fail(release, channel, StageBackingUp, err)
		}
	}
	backupDir, err := Backup(e.Paths, e.BackupRoot)
	if err != nil {
		e.restartBestEffort(ctx)
		return e.fail(release, channel, StageBackingUp, err)
	}

	// previousVersion is read directly from CurrentLink, not derived from
	// any separately maintained "confirmed" record -- see bootconfirm.go's
	// package doc: pending.json's own PreviousVersion field is the sole
	// authority for an open update cycle.
	previousVersion, err := e.Layout.CurrentVersion()
	if err != nil {
		e.restartBestEffort(ctx)
		return e.fail(release, channel, StageBackingUp, err)
	}
	if err := e.checkNewBackup(ctx, backupDir, releaseDir, previousVersion); err != nil {
		// Nothing refers to this backup, and a retry takes a new one.
		_ = os.RemoveAll(backupDir)
		e.restartBestEffort(ctx)
		return e.fail(release, channel, StageBackingUp, err)
	}
	// From here on a backup with a manifest is known to hold an intact
	// database; its checksums keep that provable for a later rollback.
	if err := e.Layout.CreatePendingMarker(release.Version, previousVersion, backupDir); err != nil {
		e.restartBestEffort(ctx)
		return e.fail(release, channel, StageBackingUp, err)
	}

	e.writeStatus(StateRunning, StageInstalling, release.Version, channel, "activating release", "")
	if _, err := e.Layout.Activate(release.Version); err != nil {
		// No service has run since the backup, so the data needs no restore.
		_ = e.Layout.DeletePendingMarker()
		e.restartBestEffort(ctx)
		return e.fail(release, channel, StageInstalling, err)
	}

	e.writeStatus(StateRunning, StageRestarting, release.Version, channel, "restarting services", "")
	if e.Services != nil {
		if err := e.Services.Start(ctx); err != nil {
			return e.rollback(ctx, release, channel, previousVersion, backupDir, err)
		}
	}

	e.writeStatus(StateRunning, StageHealthCheck, release.Version, channel, "checking health", "")
	if e.Health != nil {
		if err := e.Health.Healthy(ctx); err != nil {
			return e.rollback(ctx, release, channel, previousVersion, backupDir, err)
		}
	}

	// A successful live health check proves the candidate came up in THIS
	// process's live restart -- it does not prove it survives a real,
	// cold boot (a different boot order, a systemd dependency issue, a
	// crash a few seconds later). pending.json therefore stays exactly as
	// written above; only a real boot's mupibox-boot-confirm run may
	// delete it. See bootconfirm.go.
	e.writeStatus(StateRunning, StageSyncingRuntime, release.Version, channel, "syncing release runtime", "")
	if e.System != nil {
		targetSet, setErr := RuntimeFileSetFor(releaseDir)
		if setErr != nil {
			fmt.Fprintf(os.Stderr, "WARNING: compute release runtime set: %v\n", setErr)
		} else {
			var previousReleaseDir string
			if previousVersion != "" {
				previousReleaseDir, _ = e.Layout.ReleaseDir(previousVersion)
			}
			priorSet, priorErr := RuntimeFileSetFor(previousReleaseDir)
			if priorErr != nil {
				fmt.Fprintf(os.Stderr, "WARNING: compute previous release runtime set: %v\n", priorErr)
			} else if err := SyncReleaseRuntime(ctx, e.System, e.Layout.systemdUnitDir(), targetSet, priorSet); err != nil {
				// A confirmed-healthy backend with a runtime-sync hiccup is
				// not rolled back here -- boot confirmation still has the
				// final say after the reboot triggered below.
				fmt.Fprintf(os.Stderr, "WARNING: release-runtime sync failed: %v\n", err)
			}
		}
	}
	if e.HostSync != nil {
		if err := e.HostSync(ctx, releaseDir); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: host preparation (sync-runtime-systemd.sh) failed: %v\n", err)
		}
	}

	e.writeStatus(StateRunning, StageRebootPending, release.Version, channel, "update installed, awaiting boot confirmation", "")

	// The controlled reboot is not optional (see INST-001 design): without
	// it, pending.json could stay open indefinitely, and a much later,
	// unrelated boot failure would then incorrectly restore this backup.
	if e.System != nil {
		if err := e.System.Reboot(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: triggering confirmation reboot failed: %v\n", err)
		}
	}
	return nil
}

// newBackupCheckTimeout bounds the integrity check of a new backup; the
// services are stopped meanwhile.
const newBackupCheckTimeout = 2 * time.Minute

// checkNewBackup refuses an update whose rollback would not work: the backup
// must hold an intact database. Nothing has been activated yet, so stopping
// here costs nothing, while a damaged database found during a rollback leaves
// no way back.
func (e *Engine) checkNewBackup(ctx context.Context, backupDir, releaseDir, previousVersion string) error {
	if e.Paths.Database == "" {
		return nil
	}
	absent, err := backupWithoutDatabase(backupDir)
	if err != nil {
		return err
	}
	var previousReleaseDir string
	if previousVersion != "" {
		if previousReleaseDir, err = e.Layout.ReleaseDir(previousVersion); err != nil {
			return err
		}
	}
	if absent {
		if previousVersion == "" {
			return nil // first installation
		}
		return fmt.Errorf("update not started: no database at %s to back up", e.Paths.Database)
	}
	checkCtx, cancel := context.WithTimeout(ctx, newBackupCheckTimeout)
	defer cancel()
	if err := checkDatabase(checkCtx, filepath.Join(backupDir, backupDatabaseName), releaseDir, previousReleaseDir); err != nil {
		return fmt.Errorf("update not started, the backup is not usable: %w", err)
	}
	return nil
}

// serviceRecoveryTimeout bounds a best-effort service start on a failure
// path. It runs on a fresh context: the caller's may already be used up, and
// the box must not stay without its backend because of that.
const serviceRecoveryTimeout = time.Minute

func (e *Engine) restartBestEffort(ctx context.Context) {
	if e.Services == nil {
		return
	}
	startCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serviceRecoveryTimeout)
	defer cancel()
	if err := e.Services.Start(startCtx); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: restarting services failed: %v\n", err)
	}
}

func (e *Engine) fail(release *Release, channel Channel, stage Stage, cause error) error {
	e.writeStatus(StateFailed, StageFailed, release.Version, channel, "", cause.Error())
	return fmt.Errorf("update failed at %s: %w", stage, cause)
}

// liveRollbackTimeout bounds the in-process rollback. It runs on a fresh
// context: a hanging health check can exhaust the install context, and
// systemctl would then refuse to bring the previous release back up.
const liveRollbackTimeout = 3 * time.Minute

// recoveryRebootTimeout bounds the reboot request that hands an incomplete
// live rollback over to boot confirmation.
const recoveryRebootTimeout = 30 * time.Second

// rollback restores the previous release + persistent state after a
// restart or health-check failure post-activation -- the point past
// which the old release/state genuinely need to come back, not just an
// aborted attempt that never touched the active symlink.
//
// Recovery contract:
//  1. An unusable backup ends the cycle in recovery_failed and leaves the
//     candidate active with its own data: the previous release never runs
//     on the candidate's database. A restore that does not fit on the card,
//     or a backup that cannot be read, waits for the next boot without
//     changing anything.
//  2. pending.json moves to rollback_in_progress before anything changes.
//     If that cannot be recorded, nothing is changed and boot confirmation
//     decides after a reboot; a power cut can therefore never leave the
//     previous release active with the candidate's data behind a marker
//     that says the update is still awaiting confirmation.
//  3. rollbackLive stops (with bounded retries), activates the previous
//     release, restores, verifies the restore against the backup, records
//     RestoredAt, starts and health-checks the previous release.
//  4. Only a verified rollback removes pending.json. Anything else keeps
//     rollback_in_progress and requests a reboot: mupibox-boot-confirm
//     resumes the idempotent rollback.
func (e *Engine) rollback(ctx context.Context, release *Release, channel Channel, previousVersion, backupDir string, cause error) error {
	e.writeStatus(StateRunning, StageRollingBack, release.Version, channel, "rolling back to "+previousVersion, cause.Error())
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveRollbackTimeout)
	defer cancel()

	marker, err := e.Layout.ReadPendingMarker()
	if err == nil && marker == nil {
		err = errors.New("pending marker missing")
	}
	if err != nil {
		return e.rollbackNotStarted(ctx, release, channel, previousVersion, cause, fmt.Errorf("read recovery state: %w", err))
	}
	unverified, checkErr := CheckRestorable(rollbackCtx, e.Paths, backupDir)
	if checkErr == nil && unverified != "" {
		// This updater's own backup always has a manifest. If that is gone,
		// boot confirmation deals with the backup and reports it.
		checkErr = errors.New(unverified)
	}
	if checkErr != nil {
		if errors.Is(checkErr, ErrBackupUnusable) {
			return e.rollbackImpossible(ctx, release, channel, *marker, previousVersion, cause, checkErr)
		}
		return e.rollbackDeferred(ctx, release, channel, *marker, previousVersion, cause, checkErr)
	}
	if marker.Phase != PhaseRollbackInProgress {
		m, err := e.Layout.TransitionPhase(*marker, PhaseRollbackInProgress)
		if err != nil {
			return e.rollbackNotStarted(ctx, release, channel, previousVersion, cause, fmt.Errorf("record rollback: %w", err))
		}
		marker = &m
	}
	issues, err := e.rollbackLive(rollbackCtx, *marker, previousVersion, backupDir)
	if err != nil {
		return e.handOverRollback(ctx, release, channel, previousVersion, cause, err)
	}
	if err := e.Layout.DeletePendingMarker(); err != nil {
		// RestoredAt is recorded, so boot confirmation only closes the cycle
		// and does not restore the backup over newer data again.
		fmt.Fprintf(os.Stderr, "WARNING: removing pending marker after rollback failed: %v\n", err)
	}
	// The message stays "rolled back to <version>" (the admin page
	// recognizes it); what the previous release runs without is part of the
	// error text it shows, so a port conflict stays visible without making
	// the rollback count as failed.
	errText := cause.Error()
	if len(issues) > 0 {
		errText += "; after the rollback: " + strings.Join(issues, "; ")
	}
	e.writeStatus(StateFailed, StageFailed, release.Version, channel, "rolled back to "+previousVersion, errText)
	return fmt.Errorf("update failed after activation, rolled back to %s: %w", previousVersion, cause)
}

// rollbackLive stops the candidate before the release and the database are
// swapped back -- systemctl start leaves a running unit alone, so without
// the stop the candidate keeps running on the restored database -- and
// then starts the previous release. It returns what the previous release
// runs without (optional units, listeners), which does not fail it.
func (e *Engine) rollbackLive(ctx context.Context, marker PendingMarker, previousVersion, backupDir string) ([]string, error) {
	if err := stopForRestore(ctx, e.Services); err != nil {
		return nil, fmt.Errorf("stop candidate services: %w", err)
	}
	if previousVersion != "" {
		if _, err := e.Layout.Activate(previousVersion); err != nil {
			return nil, fmt.Errorf("activate %s: %w", previousVersion, err)
		}
		current, err := e.Layout.CurrentVersion()
		if err != nil {
			return nil, fmt.Errorf("verify active release: %w", err)
		}
		if current != previousVersion {
			return nil, fmt.Errorf("active release is %q, expected %q", current, previousVersion)
		}
	}
	if err := restoreBackup(e.Paths, backupDir); err != nil {
		return nil, fmt.Errorf("restore persistent state: %w", err)
	}
	if err := VerifyRestored(e.Paths, backupDir); err != nil {
		return nil, fmt.Errorf("verify restored state: %w", err)
	}
	if _, err := e.Layout.MarkRestored(marker, ""); err != nil {
		return nil, fmt.Errorf("record restored state: %w", err)
	}
	if e.Services != nil {
		if err := e.Services.Start(ctx); err != nil {
			return nil, fmt.Errorf("start previous release: %w", err)
		}
	}
	if e.Health != nil {
		if err := e.Health.Healthy(ctx); err != nil {
			return nil, fmt.Errorf("previous release unhealthy after restore: %w", err)
		}
	}
	if reporter, ok := e.Services.(interface{ StartIssues() []string }); ok {
		return reporter.StartIssues(), nil
	}
	return nil, nil
}

// rollbackNotStarted: the rollback intent could not be recorded, so nothing
// is changed. The candidate stays active with its data; after the reboot
// boot confirmation evaluates it and rolls back from a durable marker.
func (e *Engine) rollbackNotStarted(ctx context.Context, release *Release, channel Channel, previousVersion string, cause, reason error) error {
	e.writeStatus(StateFailed, StageFailed, release.Version, channel,
		"rollback to "+previousVersion+" not started; boot confirmation decides after reboot",
		fmt.Sprintf("%v; %v", cause, reason))
	e.requestRecoveryReboot(ctx)
	return fmt.Errorf("update failed after activation; rollback to %s not started (%v): %w", previousVersion, reason, cause)
}

// rollbackImpossible: the backup cannot bring back a consistent state. The
// cycle ends in recovery_failed (no further automatic action) and the
// candidate stays active with its own data.
func (e *Engine) rollbackImpossible(ctx context.Context, release *Release, channel Channel, marker PendingMarker, previousVersion string, cause, reason error) error {
	if _, err := e.Layout.TransitionPhase(marker, PhaseRecoveryFailed); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: recording recovery_failed failed: %v\n", err)
	}
	e.writeStatus(StateFailed, StageFailed, release.Version, channel,
		"rollback to "+previousVersion+" impossible; "+release.Version+" stays active with its data",
		fmt.Sprintf("%v; %v", cause, reason))
	e.restartBestEffort(ctx)
	return fmt.Errorf("update failed after activation; rollback to %s impossible (%v): %w", previousVersion, reason, cause)
}

// rollbackDeferred: the restore cannot run right now (a full card, a backup
// that cannot be read), and nothing has changed. The rollback is recorded and runs on the next boot.
func (e *Engine) rollbackDeferred(ctx context.Context, release *Release, channel Channel, marker PendingMarker, previousVersion string, cause, reason error) error {
	if marker.Phase != PhaseRollbackInProgress {
		if _, err := e.Layout.TransitionPhase(marker, PhaseRollbackInProgress); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: recording deferred rollback failed: %v\n", err)
		}
	}
	e.writeStatus(StateFailed, StageFailed, release.Version, channel,
		"rollback to "+previousVersion+" waits for the next boot",
		fmt.Sprintf("%v; %v", cause, reason))
	e.restartBestEffort(ctx)
	return fmt.Errorf("update failed after activation; rollback to %s deferred (%v): %w", previousVersion, reason, cause)
}

// requestRecoveryReboot asks for the reboot that lets boot confirmation
// take over. If the request fails, the services are started again, so the
// box is not left without its backend until someone power-cycles it; the
// durable marker still makes the next boot resume.
func (e *Engine) requestRecoveryReboot(ctx context.Context) {
	if e.System == nil {
		e.restartBestEffort(ctx)
		return
	}
	rebootCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryRebootTimeout)
	defer cancel()
	if err := e.System.Reboot(rebootCtx); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: triggering recovery reboot failed: %v\n", err)
		e.restartBestEffort(ctx)
	}
}

// handOverRollback keeps the recovery state for the next attempt: the
// pending marker is in rollback_in_progress (fresh attempt budget) and a
// reboot lets mupibox-boot-confirm finish the rollback before the box is
// used again.
func (e *Engine) handOverRollback(ctx context.Context, release *Release, channel Channel, previousVersion string, cause, rollbackErr error) error {
	marker, err := e.Layout.ReadPendingMarker()
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "WARNING: reading pending marker for rollback hand-over failed: %v\n", err)
	case marker == nil:
		fmt.Fprintf(os.Stderr, "WARNING: pending marker missing; boot confirmation cannot resume the rollback\n")
	case marker.Phase != PhaseRollbackInProgress:
		if _, err := e.Layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: marking rollback for boot confirmation failed: %v\n", err)
		}
	}
	e.writeStatus(StateFailed, StageFailed, release.Version, channel,
		"rollback to "+previousVersion+" incomplete, finishing after reboot",
		fmt.Sprintf("%v; live rollback: %v", cause, rollbackErr))
	e.requestRecoveryReboot(ctx)
	return fmt.Errorf("update failed after activation; live rollback to %s incomplete (%v), boot confirmation resumes it: %w", previousVersion, rollbackErr, cause)
}
