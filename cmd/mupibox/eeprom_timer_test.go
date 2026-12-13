package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeferredEEPROMTimerIsPackagedAndCalledOnAllInstallPaths(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(name string) string {
		t.Helper()
		buf, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(buf)
	}
	timer := read("deploy/mupibox-eeprom-check.timer")
	for _, required := range []string{"OnActiveSec=2min", "AccuracySec=15s", "Unit=rpi-eeprom-update.service", "WantedBy=timers.target"} {
		if !strings.Contains(timer, required) {
			t.Errorf("timer missing %q", required)
		}
	}
	for _, forbidden := range []string{"\nOnBootSec=", "\nOnUnitActiveSec=", "\nExecStart=", "\nPersistent=true"} {
		if strings.Contains(timer, forbidden) {
			t.Errorf("timer must not set %q", forbidden)
		}
	}
	helper := read("scripts/configure-eeprom-check-timer.sh")
	for _, required := range []string{
		"systemctl disable rpi-eeprom-update.service",
		"systemctl enable --now mupibox-eeprom-check.timer",
		"systemctl cat rpi-eeprom-update.service",
		"systemctl cat mupibox-eeprom-check.timer",
	} {
		if !strings.Contains(helper, required) {
			t.Errorf("migration helper missing %q", required)
		}
	}
	if strings.Contains(helper, "systemctl mask") || strings.Contains(helper, "systemctl stop rpi-eeprom-update.service") {
		t.Error("must preserve firmware updater and not terminate an in-progress check")
	}
	for name, required := range map[string][]string{
		"release/runtime-inputs.json":     {"deploy/mupibox-eeprom-check.timer", "scripts/configure-eeprom-check-timer.sh"},
		"scripts/install-from-release.sh": {"deploy/mupibox-eeprom-check.timer", "configure-eeprom-check-timer.sh"},
		"scripts/sync-runtime-systemd.sh": {"configure-eeprom-check-timer.sh"},
	} {
		s := read(name)
		for _, token := range required {
			if !strings.Contains(s, token) {
				t.Errorf("%s missing %q", name, token)
			}
		}
	}
}

func TestDeferredEEPROMTimerMigration(t *testing.T) {
	script := filepath.Join("..", "..", "scripts", "configure-eeprom-check-timer.sh")
	for _, tt := range []struct {
		name, mode    string
		installed     bool
		want, notWant []string
	}{
		{"enabled updater", "enabled", true, []string{"disable rpi-eeprom-update.service", "enable --now mupibox-eeprom-check.timer"}, []string{"stop ", "mask ", "restart "}},
		{"masked updater", "masked", true, nil, []string{"disable ", "enable --now ", "stop ", "mask "}},
		{"missing updater", "enabled", false, nil, []string{"disable ", "enable --now ", "stop ", "mask "}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			shim := filepath.Join(dir, "systemctl")
			mock := `#!/bin/sh
echo "$*" >> "$EEPROM_TEST_CALLS"
case "$1" in
  cat)
    if [ "$2" = rpi-eeprom-update.service ] && [ "$EEPROM_TEST_INSTALLED" != 1 ]; then exit 1; fi
    exit 0 ;;
  is-enabled)
    echo "$EEPROM_TEST_MODE"
    exit 0 ;;
  disable|enable)
    exit 0 ;;
esac
exit 1
`
			if err := os.WriteFile(shim, []byte(mock), 0755); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(dir, "calls")
			cmd := exec.Command("bash", script)
			installed := "0"
			if tt.installed {
				installed = "1"
			}
			cmd.Env = append(os.Environ(),
				"PATH="+dir+":"+os.Getenv("PATH"),
				"EEPROM_TEST_CALLS="+calls,
				"EEPROM_TEST_MODE="+tt.mode,
				"EEPROM_TEST_INSTALLED="+installed)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("migration helper failed: %v\n%s", err, out)
			}
			trace, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			called := string(trace)
			for _, required := range tt.want {
				if !strings.Contains(called, required) {
					t.Errorf("expected %q, got %q", required, called)
				}
			}
			for _, forbidden := range tt.notWant {
				if strings.Contains(called, forbidden) {
					t.Errorf("unexpected %q in %q", forbidden, called)
				}
			}
			if tt.mode == "enabled" && tt.installed &&
				strings.Index(called, "disable rpi-eeprom-update.service") > strings.Index(called, "enable --now mupibox-eeprom-check.timer") {
				t.Errorf("disable direct activation before enabling timer: %q", called)
			}
		})
	}
}
