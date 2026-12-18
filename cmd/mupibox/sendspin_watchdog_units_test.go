package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The Sendspin stall watchdog used to run for timers.target on every box and
// started a Python process every 15 s even without Sendspin. Its timer now
// follows mupibox-sendspin.service.
func TestSendspinWatchdogTimerFollowsSendspinService(t *testing.T) {
	timer := string(mustReadFile(t, filepath.Join("..", "..", "deploy", "mupibox-sendspin-watchdog.timer")))
	for _, want := range []string{
		"\nBindsTo=mupibox-sendspin.service\n", "\nAfter=mupibox-sendspin.service\n",
		// Without the implicit Before=timers.target, timers.target never
		// waits for Sendspin (and the network) at boot.
		"\nDefaultDependencies=no\n", "\nConflicts=shutdown.target\n", "\nBefore=shutdown.target\n",
		"\nOnActiveSec=", "\nOnUnitActiveSec=15s\n", "\nUnit=mupibox-sendspin-watchdog.service\n",
		// Earlier releases need the timers.target link after a rollback.
		"\n[Install]\nWantedBy=timers.target\n",
	} {
		if !strings.Contains(timer, want) {
			t.Errorf("mupibox-sendspin-watchdog.timer is missing %q", strings.TrimSpace(want))
		}
	}
	for _, forbidden := range []string{"\nOnBootSec=", "\nBefore=timers.target", "\nRequires="} {
		if strings.Contains(timer, forbidden) {
			t.Errorf("mupibox-sendspin-watchdog.timer must not contain %q", strings.TrimSpace(forbidden))
		}
	}
	service := string(mustReadFile(t, filepath.Join("..", "..", "deploy", "mupibox-sendspin.service")))
	if !strings.Contains(service, "\nWants=mupibox-sendspin-watchdog.timer\n") {
		t.Error("mupibox-sendspin.service must start the watchdog timer (Wants=)")
	}
	sync := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh")))
	// The sync script must leave the timers.target link alone: enabling it
	// would undo an administrator's choice, removing it would leave an
	// earlier release without its watchdog after a rollback.
	for _, forbidden := range []string{"ensure_enabled mupibox-sendspin-watchdog.timer", "enable mupibox-sendspin-watchdog.timer", "disable mupibox-sendspin-watchdog.timer", "timers.target.wants/mupibox-sendspin-watchdog.timer"} {
		if strings.Contains(sync, forbidden) {
			t.Errorf("sync-runtime-systemd.sh must not contain %q", forbidden)
		}
	}
}

// sendspinWatchdogMigration returns the migration block of the real sync
// script with /etc/systemd/system moved below root.
func sendspinWatchdogMigration(t *testing.T, root string) string {
	t.Helper()
	sync := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh")))
	start := strings.Index(sync, "# The Sendspin watchdog timer follows mupibox-sendspin.service")
	end := strings.Index(sync, "ensure_enabled mupibox-shutdown-sound.service")
	if start < 0 || end < start {
		t.Fatal("sendspin watchdog migration block not found in sync-runtime-systemd.sh")
	}
	return strings.ReplaceAll(sync[start:end], "/etc/systemd/system", filepath.Join(root, "etc", "systemd", "system"))
}

func TestSendspinWatchdogMigrationOnExistingInstall(t *testing.T) {
	stop := []string{"is-active --quiet mupibox-sendspin.service", "stop mupibox-sendspin-watchdog.timer"}
	keep := []string{"is-active --quiet mupibox-sendspin.service"}
	for _, tc := range []struct {
		name       string
		legacyLink bool
		sendspinUp bool
		wantCalls  []string
	}{
		{"upgrade, timer enabled by an earlier release, Sendspin off", true, false, stop},
		{"upgrade, timer enabled by an earlier release, Sendspin running", true, true, keep},
		{"fresh install or timer disabled by an administrator, Sendspin off", false, false, stop},
		{"fresh install or timer disabled by an administrator, Sendspin running", false, true, keep},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			wants := filepath.Join(root, "etc", "systemd", "system", "timers.target.wants")
			if err := os.MkdirAll(wants, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(wants, "mupibox-sendspin-watchdog.timer")
			if tc.legacyLink {
				if err := os.Symlink("/etc/systemd/system/mupibox-sendspin-watchdog.timer", link); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(root, "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(root, "calls")
			fake := `#!/bin/sh
echo "$*" >> "$CALLS"
case "$1" in
  is-active) [ "$SENDSPIN_UP" = 1 ] ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			up := "0"
			if tc.sendspinUp {
				up = "1"
			}
			block := sendspinWatchdogMigration(t, root)
			// Run twice: the block runs on every update and post-boot sync.
			var got []string
			for run := 0; run < 2; run++ {
				_ = os.Remove(calls)
				cmd := exec.Command("bash", "-euo", "pipefail", "-c", block)
				cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CALLS="+calls, "SENDSPIN_UP="+up)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("migration run %d failed: %v\n%s", run+1, err, out)
				}
				raw, _ := os.ReadFile(calls)
				got = strings.Split(strings.TrimSpace(string(raw)), "\n")
				if strings.Join(got, "|") != strings.Join(tc.wantCalls, "|") {
					t.Fatalf("run %d: systemctl calls = %q, want %q", run+1, got, tc.wantCalls)
				}
			}
			if _, err := os.Lstat(link); (err == nil) != tc.legacyLink {
				t.Fatalf("timers.target link present = %v, want it unchanged (%v)", err == nil, tc.legacyLink)
			}
		})
	}
}
