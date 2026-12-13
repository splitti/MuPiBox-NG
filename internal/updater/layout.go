package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Layout is the on-disk versioned-release model (ROADMAP.md §41.3 /
// Alpha-distribution round, owner-preferred concept):
//
//	<Root>/releases/<version>/   -- one immutable payload per version
//	<Root>/current -> releases/<version>  -- atomic symlink, the active one
//
// Root defaults to /opt/mupibox-release in production (deliberately NOT
// /opt/mupibox-ng, which is this test-host's private Git checkout path --
// see CLAUDE.md's DEV/TEST-Rollenverteilung; a release-artifact box has no
// Git checkout at all). Persistent state (database, settings, uploaded
// artwork, Spotify/TTS config) is untouched by this package: it already
// lives under /var/lib/mupibox-ng, /etc/mupibox-ng and /srv/mupibox
// (see CLAUDE.md's Pfadkonvention), outside any release directory, so
// activating a new release never moves or risks it.
type Layout struct {
	Root string
	// SystemdUnitDir overrides the destination for installed unit/timer/
	// drop-in files (release-runtime sync, recovery bootstrap unit).
	// Empty means the real /etc/systemd/system -- tests set this to a
	// temp directory so they never touch the host's actual unit
	// directory.
	SystemdUnitDir string
}

func (l Layout) systemdUnitDir() string {
	if l.SystemdUnitDir != "" {
		return l.SystemdUnitDir
	}
	return "/etc/systemd/system"
}

var versionDirName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (l Layout) ReleasesDir() string { return filepath.Join(l.Root, "releases") }
func (l Layout) CurrentLink() string { return filepath.Join(l.Root, "current") }

// StateDir holds the INST-001 boot-confirmation marker files (see
// bootconfirm.go's package doc): pending.json, confirmed-version,
// last-boot-confirm.json. Never nested under a release directory --
// completely independent of which version current points at.
func (l Layout) StateDir() string { return filepath.Join(l.Root, "state") }

// RecoveryDir holds the crash-safe recovery bootstrap (the boot-confirm
// binary and its VERSION marker) at a stable path outside every release
// directory -- see bootconfirm.go's InstallRecoveryBootstrap. Deliberately
// never resolved through CurrentLink: a rollback may need to run this
// binary while current points at a release that predates INST-001
// entirely and never shipped it.
func (l Layout) RecoveryDir() string { return filepath.Join(l.Root, "recovery") }
func (l Layout) RecoveryBinPath() string {
	return filepath.Join(l.RecoveryDir(), "bin", "mupibox-boot-confirm")
}
func (l Layout) RecoveryVersionPath() string { return filepath.Join(l.RecoveryDir(), "VERSION") }

// ReleaseDir returns the immutable payload directory for a version,
// rejecting anything that isn't a safe, single path segment -- version
// strings ultimately come from a manifest (network-controlled content),
// so this is the one place that stands between manifest-controlled text
// and a filesystem path.
func (l Layout) ReleaseDir(version string) (string, error) {
	if !versionDirName.MatchString(version) {
		return "", fmt.Errorf("unsafe version string %q", version)
	}
	return filepath.Join(l.ReleasesDir(), version), nil
}

// StagingDir is a sibling of ReleasesDir, not inside it, so a half-
// extracted archive is never mistaken for a real, activatable release
// (Activate only ever points at ReleasesDir entries).
func (l Layout) StagingDir(version string) (string, error) {
	if !versionDirName.MatchString(version) {
		return "", fmt.Errorf("unsafe version string %q", version)
	}
	return filepath.Join(l.Root, "staging", version), nil
}

// CurrentVersion reads the active release's version from the current
// symlink's target directory name. Returns "" if no release has ever
// been activated yet (fresh install via this engine, or an install that
// predates it).
func (l Layout) CurrentVersion() (string, error) {
	target, err := os.Readlink(l.CurrentLink())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return filepath.Base(target), nil
}

// Activate atomically points CurrentLink at the given release, returning
// the previous target (empty if none) so the caller can offer rollback.
// Uses a temp-symlink-then-rename so CurrentLink is never observed
// half-updated -- Rename onto an existing path is atomic on the same
// filesystem, which Root always is here (both are directories the same
// package creates under one Root).
func (l Layout) Activate(version string) (previous string, err error) {
	releaseDir, err := l.ReleaseDir(version)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(releaseDir); statErr != nil {
		return "", fmt.Errorf("release %s is not staged: %w", version, statErr)
	}
	previous, _ = l.CurrentVersion()
	tmp := l.CurrentLink() + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(releaseDir, tmp); err != nil {
		return previous, err
	}
	if err := os.Rename(tmp, l.CurrentLink()); err != nil {
		return previous, err
	}
	// The rename itself is already crash-safe on a journaled filesystem
	// (CurrentLink is observed as either the old or the new target, never
	// corrupted) even without this -- but without an explicit directory
	// fsync, a power loss shortly after can leave the rename un-committed,
	// silently reverting a just-completed activation. Not required for
	// correctness (see INST-001 design), but makes the outcome
	// deterministic instead of racing the filesystem's own journal commit
	// interval.
	_ = fsyncDir(l.Root)
	return previous, nil
}

// EnsureRoot creates the layout's directory skeleton if missing.
func (l Layout) EnsureRoot() error {
	for _, dir := range []string{
		l.Root, l.ReleasesDir(), filepath.Join(l.Root, "staging"),
		l.StateDir(), filepath.Join(l.RecoveryDir(), "bin"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	return nil
}
