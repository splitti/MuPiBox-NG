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
	for _, want := range []string{"\nBindsTo=mupibox-sendspin.service\n", "\nAfter=mupibox-sendspin.service\n", "\nOnActiveSec=", "\nOnUnitActiveSec=15s\n", "\nUnit=mupibox-sendspin-watchdog.service\n"} {
		if !strings.Contains(timer, want) {
			t.Errorf("mupibox-sendspin-watchdog.timer is missing %q", strings.TrimSpace(want))
		}
	}
	// An [Install] section would let timers.target start the timer, and
	// BindsTo= would then pull in Sendspin at every boot.
	for _, forbidden := range []string{"\n[Install]", "\nWantedBy=", "\nOnBootSec="} {
		if strings.Contains(timer, forbidden) {
			t.Errorf("mupibox-sendspin-watchdog.timer must not contain %q", strings.TrimSpace(forbidden))
		}
	}
	service := string(mustReadFile(t, filepath.Join("..", "..", "deploy", "mupibox-sendspin.service")))
	if !strings.Contains(service, "\nWants=mupibox-sendspin-watchdog.timer\n") {
		t.Error("mupibox-sendspin.service must start the watchdog timer (Wants=)")
	}
	sync := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh")))
	if strings.Contains(sync, "ensure_enabled mupibox-sendspin-watchdog.timer") {
		t.Error("sync-runtime-systemd.sh must no longer enable the watchdog timer for timers.target")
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
	for _, tc := range []struct {
		name          string
		legacyLink    bool
		sendspinUp    bool
		disableFails  bool
		wantCalls     []string
		wantLinkAfter bool
	}{
		{"enabled timer, Sendspin off", true, false, false, []string{"disable mupibox-sendspin-watchdog.timer", "is-active --quiet mupibox-sendspin.service", "stop mupibox-sendspin-watchdog.timer"}, false},
		{"enabled timer, Sendspin running", true, true, false, []string{"disable mupibox-sendspin-watchdog.timer", "is-active --quiet mupibox-sendspin.service"}, false},
		{"disable fails, link removed directly", true, false, true, []string{"disable mupibox-sendspin-watchdog.timer", "is-active --quiet mupibox-sendspin.service", "stop mupibox-sendspin-watchdog.timer"}, false},
		{"already migrated, Sendspin running", false, true, false, []string{"is-active --quiet mupibox-sendspin.service"}, false},
		{"already migrated, Sendspin off", false, false, false, []string{"is-active --quiet mupibox-sendspin.service", "stop mupibox-sendspin-watchdog.timer"}, false},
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
  disable) [ "$DISABLE_FAILS" = 1 ] && exit 1; rm -f "$LINK" ;;
  is-active) [ "$SENDSPIN_UP" = 1 ] ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			flag := func(on bool) string {
				if on {
					return "1"
				}
				return "0"
			}
			cmd := exec.Command("bash", "-euo", "pipefail", "-c", sendspinWatchdogMigration(t, root))
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CALLS="+calls, "LINK="+link,
				"SENDSPIN_UP="+flag(tc.sendspinUp), "DISABLE_FAILS="+flag(tc.disableFails))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("migration failed: %v\n%s", err, out)
			}
			raw, _ := os.ReadFile(calls)
			got := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if strings.Join(got, "|") != strings.Join(tc.wantCalls, "|") {
				t.Fatalf("systemctl calls = %q, want %q", got, tc.wantCalls)
			}
			if _, err := os.Lstat(link); (err == nil) != tc.wantLinkAfter {
				t.Fatalf("timers.target link present = %v, want %v", err == nil, tc.wantLinkAfter)
			}
		})
	}
}
