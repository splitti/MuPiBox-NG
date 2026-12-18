// Command mupibox-updater is the one privileged install/update orchestrator
// (ROADMAP.md §41.3): the only thing that actually stages a release,
// backs up persistent state, activates it and restarts services. It is
// never started directly by an unprivileged client -- mupibox-system-
// agent's "artifact-update" action starts it (as root, via a templated
// systemd oneshot unit, mirroring the existing release-update/
// mupibox-update@.service pattern for the git-based updater) after
// validating the requested version string; a root-run `mupi-update` CLI
// invokes it the same way a human running install-dietpi.sh already runs
// other root-only scripts directly.
//
// It must never be started by the unprivileged mupibox-ng process itself.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"mupibox/internal/updater"
)

const (
	defaultRoot        = "/opt/mupibox-release"
	defaultDatabase    = "/var/lib/mupibox-ng/mupibox.db"
	defaultSystemConf  = "/etc/mupibox-ng/config.json"
	defaultSpotifyDir  = "/var/lib/mupibox-ng/spotify"
	defaultBackupRoot  = "/var/lib/mupibox-ng/backups"
	defaultStatusPath  = "/var/lib/mupibox-ng/updates/status.json"
	defaultHealthURL   = "http://127.0.0.1:8090/api/health"
	healthCheckTimeout = 30 * time.Second
	healthCheckDelay   = 2 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mupibox-updater:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("mupibox-updater", flag.ExitOnError)
	manifestSource := fs.String("manifest", "", "manifest source (https:// URL or file:// path)")
	channel := fs.String("channel", string(updater.ChannelAuto), "update channel (auto|stable|alpha|test|development)")
	root := fs.String("root", defaultRoot, "release root directory")
	database := fs.String("database", defaultDatabase, "path to mupibox.db")
	systemConfig := fs.String("system-config", defaultSystemConf, "path to config.json")
	spotifyDir := fs.String("spotify-dir", defaultSpotifyDir, "path to the Spotify config directory")
	backupRoot := fs.String("backup-root", defaultBackupRoot, "directory to store pre-update backups in")
	statusPath := fs.String("status", defaultStatusPath, "path to write structured status JSON to")
	healthURL := fs.String("health-url", defaultHealthURL, "health check URL to poll after restart")
	units := fs.String("units", "mupibox-ng.service,mupibox-system-agent.service", "comma-separated critical systemd units to stop/start; a start failure rolls back")
	optionalUnits := fs.String("optional-units", "mupibox-ui.service,mupibox-spotify.service,mupibox-sendspin.service", "comma-separated systemd units to restart best-effort; start failure does not roll back")
	expectVersion := fs.String("expect-version", "", "refuse to install unless the manifest's resolved version matches exactly (safety check against a manifest changing between an admin's check and install click)")
	printStatus := fs.Bool("print-status", false, "print the current status JSON and exit (no update performed)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	statusStore := updater.NewStatusStore(*statusPath)
	if *printStatus {
		status, err := statusStore.Read()
		if err != nil {
			return err
		}
		fmt.Printf("%+v\n", status)
		return nil
	}
	if *manifestSource == "" {
		return fmt.Errorf("-manifest is required")
	}
	ch := updater.Channel(*channel)

	layout := updater.Layout{Root: *root}
	paths := updater.PersistentPaths{Database: *database, SystemConfig: *systemConfig, SpotifyConfig: *spotifyDir}
	services := &updater.SystemctlServices{
		Units:          splitCommaList(*units),
		OptionalUnits:  splitCommaList(*optionalUnits),
		SocketUnits:    []string{"mupibox-web-port80.socket"},
		DependentUnits: []string{"mupibox-web-port80.service"},
	}
	health := retryingHealthChecker{inner: updater.HTTPHealthChecker{URL: *healthURL}, timeout: healthCheckTimeout, delay: healthCheckDelay}

	engine := updater.New(layout, paths, *backupRoot, statusStore, services, health, updater.Systemctl{})
	engine.Log = os.Stderr
	engine.HostSync = hostSync

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	var release *updater.Release
	var err error
	if *expectVersion != "" {
		release, err = updater.ResolveExactRelease(ctx, *manifestSource, ch, *expectVersion)
		if err != nil {
			return fmt.Errorf("resolve requested release: %w", err)
		}
		current, _ := layout.CurrentVersion()
		if current == release.Version {
			fmt.Printf("already at requested version %s\n", release.Version)
			return nil
		}
	} else {
		var available bool
		release, available, err = engine.Check(ctx, *manifestSource, ch)
		if err != nil {
			return fmt.Errorf("check manifest: %w", err)
		}
		if release == nil {
			return fmt.Errorf("no release published on channel %s", ch)
		}
		if !available {
			fmt.Printf("already up to date at %s\n", release.Version)
			return nil
		}
	}

	fmt.Printf("installing %s (channel %s)...\n", release.Version, ch)
	if err := engine.Install(ctx, ch, release); err != nil {
		return err
	}
	fmt.Printf("installed %s\n", release.Version)
	return nil
}

// hostSync runs the activated release's host preparation before the
// confirmation reboot. Since INST-001 the Admin update no longer ran
// sync-runtime-systemd.sh at all, so groups, directories (the standby
// logind drop-in directory), masks and newly enabled units were missing on
// boxes updated from the Admin page.
func hostSync(ctx context.Context, releaseDir string) error {
	script := filepath.Join(releaseDir, "scripts", "sync-runtime-systemd.sh")
	if _, err := os.Stat(script); err != nil {
		return nil // older release layout without the script
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script, releaseDir, "--reboot-pending")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func splitCommaList(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// retryingHealthChecker polls a couple of times with a short delay --
// a freshly restarted mupibox-ng needs a moment to bind its listener,
// and a single immediate probe would false-negative almost every time.
type retryingHealthChecker struct {
	inner   updater.HealthChecker
	timeout time.Duration
	delay   time.Duration
}

func (r retryingHealthChecker) Healthy(ctx context.Context) error {
	deadline := time.Now().Add(r.timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		// A hanging attempt must not outlive the retry budget.
		attemptCtx, cancel := context.WithDeadline(ctx, deadline)
		lastErr = r.inner.Healthy(attemptCtx)
		cancel()
		if lastErr == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.delay):
		}
	}
	return lastErr
}
