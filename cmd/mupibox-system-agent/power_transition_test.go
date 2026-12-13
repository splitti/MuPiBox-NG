package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchedulePowerDelegatesToSystemdAndReportsRejection(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"systemctl":   "#!/bin/sh\nexit 99\n",
		"systemd-run": "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$POWER_LOG\"\nexit \"$POWER_EXIT\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	file := filepath.Join(dir, "args")
	t.Setenv("POWER_LOG", file)
	t.Setenv("POWER_EXIT", "0")
	for _, action := range []string{"poweroff", "reboot"} {
		if err := schedulePower(action); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Join([]string{"--quiet", "--collect", "--unit=mupibox-power-transition", "--on-active=1500ms", "--timer-property=AccuracySec=100ms", "--timer-property=RemainAfterElapse=no", filepath.Join(dir, "systemctl"), "--no-block", action}, "\n") + "\n"
		if string(raw) != want {
			t.Fatalf("unexpected args: %q", raw)
		}
	}
	t.Setenv("POWER_EXIT", "1")
	if err := schedulePower("poweroff"); err == nil {
		t.Fatal("systemd rejection reported as success")
	}
	if err := schedulePower("halt"); err == nil {
		t.Fatal("unsupported action accepted")
	}
}
