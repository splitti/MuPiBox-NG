// Command mupibox-boot-confirm is INST-001's boot-time update
// confirmation and crash-safe rollback (see internal/updater/
// bootconfirm.go's package doc for the full design). It is installed at
// a stable path (/opt/mupibox-release/recovery/bin/mupibox-boot-confirm)
// independent of the current release symlink, so it remains runnable
// even while CurrentLink points at a release that predates this
// mechanism entirely and never shipped it -- see
// deploy/mupibox-boot-confirm.service's ConditionPathExists, which only
// starts this binary at all when a pending.json update/rollback cycle is
// actually open.
//
// Never started directly by an unprivileged client -- always via its
// systemd unit at root, mirroring cmd/mupibox-updater's privilege
// boundary.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"mupibox/internal/updater"
)

const (
	defaultRoot          = "/opt/mupibox-release"
	defaultDatabase      = "/var/lib/mupibox-ng/mupibox.db"
	defaultSystemConf    = "/etc/mupibox-ng/config.json"
	defaultSpotifyDir    = "/var/lib/mupibox-ng/spotify"
	defaultBackupRoot    = "/var/lib/mupibox-ng/backups"
	defaultHealthURL     = "http://127.0.0.1:8090/api/health"
	defaultStatusPath    = "/var/lib/mupibox-ng/updates/status.json"
	defaultUnits         = "mupibox-ng.service,mupibox-system-agent.service"
	defaultOptionalUnits = "mupibox-ui.service,mupibox-spotify.service,mupibox-sendspin.service"
	// runTimeout bounds the whole boot-confirm run (health retry budget
	// plus rollback work) -- generous for a Pi 3 cold boot, but still
	// bounded so a stuck run does not block the boot indefinitely. The
	// unit's TimeoutStartSec is this plus updater.BootConfirmShutdownReserve,
	// so a run that reaches its deadline can still record its result and
	// request the reboot before systemd stops it. A never-healthy candidate
	// uses the 60 s health budget plus one retry pause; the rest must cover
	// the rollback's 45 s minimum, or the rollback waits for one more boot.
	runTimeout = 120 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mupibox-boot-confirm:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("mupibox-boot-confirm", flag.ExitOnError)
	root := fs.String("root", defaultRoot, "release root directory")
	database := fs.String("database", defaultDatabase, "path to mupibox.db")
	systemConfig := fs.String("system-config", defaultSystemConf, "path to config.json")
	spotifyDir := fs.String("spotify-dir", defaultSpotifyDir, "path to the Spotify config directory")
	healthURL := fs.String("health-url", defaultHealthURL, "health check URL to poll during boot confirmation")
	statusPath := fs.String("status", defaultStatusPath, "path to write final update status JSON")
	units := fs.String("units", defaultUnits, "comma-separated critical systemd units stopped/restored during rollback")
	optionalUnits := fs.String("optional-units", defaultOptionalUnits, "comma-separated systemd units stopped best-effort during rollback")
	backupRoot := fs.String("backup-root", defaultBackupRoot, "directory of the pre-update backups pruned after a confirmed update")
	logDir := fs.String("log-dir", updater.DefaultUpdateLogDir, "directory of the persistent update logs")
	if err := fs.Parse(args); err != nil {
		return err
	}

	layout := updater.Layout{Root: *root}
	paths := updater.PersistentPaths{Database: *database, SystemConfig: *systemConfig, SpotifyConfig: *spotifyDir}
	services := recoveryServices(*units, *optionalUnits)
	health := updater.HTTPHealthChecker{URL: *healthURL}

	bc := &updater.BootConfirm{
		Layout: layout, Paths: paths, Services: services, Health: health, System: updater.Systemctl{},
		Status: updater.NewStatusStore(*statusPath), BackupRoot: *backupRoot,
	}
	// The journal is in RAM on DietPi and this run may end in a rollback
	// reboot: write everything into the persistent update log as well.
	if marker, err := layout.ReadPendingMarker(); err == nil && marker != nil {
		if file, err := updater.OpenUpdateLog(*logDir, marker.CandidateVersion); err == nil {
			defer file.Close()
			log.SetOutput(io.MultiWriter(os.Stderr, file))
			log.SetFlags(log.Ldate | log.Ltime)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	err := bc.Run(ctx)
	if err != nil {
		log.Printf("boot-confirm: error: %v", err)
	}
	return err
}

func recoveryServices(units, optionalUnits string) *updater.SystemctlServices {
	return &updater.SystemctlServices{
		Units:          splitCommaList(units),
		OptionalUnits:  splitCommaList(optionalUnits),
		SocketUnits:    []string{"mupibox-web-port80.socket"},
		DependentUnits: []string{"mupibox-web-port80.service"},
		// The rollback stops Sendspin and with it the timer bound to it. If
		// every reboot request fails, the restored release runs without a
		// boot, and releases before the binding start their timer only at
		// boot (timers.target).
		BootTimers: []string{"mupibox-sendspin-watchdog.timer"},
	}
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
