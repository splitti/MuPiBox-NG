package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBusctlAndCgroupParsing(t *testing.T) {
	if got := parseBusctlString(`s "ignore"` + "\n"); got != "ignore" {
		t.Fatalf("%q", got)
	}
	if got := parseBusctlString("garbage"); got != "" {
		t.Fatalf("%q", got)
	}
	if got := processUnit("0::/system.slice/mupi_hat_control.service\n"); got != "mupi_hat_control.service" {
		t.Fatalf("%q", got)
	}
	if got := processUnit("0::/user.slice/user-0.slice/session-3.scope"); got != "session-3.scope" {
		t.Fatalf("%q", got)
	}
}

func fakeProcess(t *testing.T, root string, pid, comm, cgroup string, targets ...string) {
	t.Helper()
	dir := filepath.Join(root, pid)
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "cgroup"), []byte(cgroup), 0o644)
	for i, target := range targets {
		if err := os.Symlink(target, filepath.Join(dir, "fd", string(rune('3'+i)))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPowerButtonHostFindsOtherReaders(t *testing.T) {
	root := t.TempDir()
	oldProc, oldKey, oldActive, oldDropIn := procRoot, logindPowerKeyCmd, logindActive, logindDropInPath
	t.Cleanup(func() {
		procRoot, logindPowerKeyCmd, logindActive, logindDropInPath = oldProc, oldKey, oldActive, oldDropIn
	})
	procRoot, logindDropInPath = root, filepath.Join(root, "missing.conf")
	logindActive = func(context.Context) bool { return true }
	logindPowerKeyCmd = func(context.Context) (string, error) { return `s "poweroff"`, nil }
	fakeProcess(t, root, "412", "python3", "0::/system.slice/mupi_hat_control.service", "/dev/gpiomem", "/dev/null")
	fakeProcess(t, root, "300", "systemd-logind", "0::/system.slice/systemd-logind.service", "/dev/input/event0", "/dev/input/event0")
	fakeProcess(t, root, "500", "bash", "0::/system.slice/ssh.service", "/dev/input/event3")
	os.MkdirAll(filepath.Join(root, "self"), 0o755)

	raw, err := powerButtonHostStatus(context.Background(), "event0")
	if err != nil {
		t.Fatal(err)
	}
	var status powerButtonHost
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatal(err)
	}
	want := []deviceReader{
		{PID: 300, Command: "systemd-logind", Unit: "systemd-logind.service", Device: "/dev/input/event0"},
		{PID: 412, Command: "python3", Unit: "mupi_hat_control.service", Device: "/dev/gpiomem"},
	}
	if !reflect.DeepEqual(status.Readers, want) || !status.LogindActive || status.LogindPowerKey != "poweroff" || status.DropIn {
		t.Fatalf("%+v", status)
	}
	if _, err := powerButtonHostStatus(context.Background(), "../../etc/passwd"); err == nil {
		t.Fatal("device name must be validated")
	}
}
