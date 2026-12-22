package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// postUpdateSync prepares the real run-post-update-sync.sh in a directory of
// its own. Only the fixed paths and the wait limit are replaced. The sync
// script behind it is a stand-in that reports whether the update lock is taken.
func postUpdateSync(t *testing.T, wait string) (script, lock, log string) {
	t.Helper()
	for _, tool := range []string{"bash", "flock"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not available")
		}
	}
	dir := t.TempDir()
	root, logs := filepath.Join(dir, "release"), filepath.Join(dir, "logs")
	lock, log = filepath.Join(dir, "update.lock"), filepath.Join(logs, "update.log")
	for _, path := range []string{filepath.Join(root, "scripts"), logs} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	text := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "run-post-update-sync.sh")))
	for _, fixed := range [][2]string{
		{"/opt/mupibox-release/current", root},
		{"/var/lib/mupibox-ng/updates/logs", logs},
		{"/run/mupibox-ng-system-updates.lock", lock},
		{"LOCK_WAIT=1800", "LOCK_WAIT=" + wait},
	} {
		text = strings.ReplaceAll(text, fixed[0], fixed[1])
	}
	script = filepath.Join(dir, "run.sh")
	for path, content := range map[string]string{
		script:                         text,
		log:                            "",
		filepath.Join(logs, "current"): "update.log\n",
		filepath.Join(root, "VERSION"): "9.9.9\n",
		filepath.Join(root, "scripts", "sync-runtime-systemd.sh"): `if flock -n "` + lock + `" true; then echo "lock: free"; else echo "lock: taken"; fi
[ -e /proc/$$/fd/9 ] && echo "lock: inherited"
grep -q 'DPkg::Lock::Timeout' "$APT_CONFIG" && echo "apt: waits"
echo "sync: $2"
`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return script, lock, log
}

func holdLock(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func TestPostUpdateSyncHoldsTheUpdateLock(t *testing.T) {
	script, lock, log := postUpdateSync(t, "30")
	if out, err := exec.Command("bash", script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	text := string(mustReadFile(t, log))
	for _, want := range []string{"lock: taken", "apt: waits", "sync: --post-boot", "finished (exit 0)"} {
		if !strings.Contains(text, want) {
			t.Errorf("update log misses %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "lock: inherited") {
		t.Error("a process started by the sync could keep the update lock")
	}
	// The lock is free again: the next update may start.
	file := holdLock(t, lock)
	file.Close()
}

func TestPostUpdateSyncWaitsForARunningUpdate(t *testing.T) {
	script, lock, log := postUpdateSync(t, "30")
	other := holdLock(t, lock)
	cmd := exec.Command("bash", script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(string(mustReadFile(t, log)), "another update is active") {
		if time.Now().After(deadline) {
			t.Fatalf("the sync does not wait:\n%s", mustReadFile(t, log))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if text := string(mustReadFile(t, log)); strings.Contains(text, "sync: ") {
		t.Fatalf("the sync ran next to the other update:\n%s", text)
	}
	other.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if text := string(mustReadFile(t, log)); !strings.Contains(text, "lock: taken") || !strings.Contains(text, "finished (exit 0)") {
		t.Fatalf("the sync did not run with the lock afterwards:\n%s", text)
	}
}

// A stuck update must not cost the confirmed release its host preparation.
func TestPostUpdateSyncRunsAfterTheWaitLimit(t *testing.T) {
	script, lock, log := postUpdateSync(t, "1")
	holdLock(t, lock)
	if out, err := exec.Command("bash", script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if text := string(mustReadFile(t, log)); !strings.Contains(text, "continuing without the lock") || !strings.Contains(text, "sync: --post-boot") {
		t.Fatalf("the sync was lost:\n%s", text)
	}
}

func TestDependencySyncNamesFailedSteps(t *testing.T) {
	text := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "sync-runtime-dependencies.sh")))
	// The real step runner and summary, with two harmless steps in between.
	first, last := strings.Index(text, `run_optional "`), strings.LastIndex(text, `run_optional "`)
	if first < 0 || last < first {
		t.Fatal("no steps found")
	}
	end := last + strings.Index(text[last:], "\n") + 1
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(steps string) string {
		cmd := exec.Command("bash", "-c", text[:first]+steps+text[end:], "bash", dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	if out := run("run_optional \"first part\" false\nrun_optional \"second part\" true\nrun_optional \"third part\" false\n"); !strings.Contains(out, "2 synchronization step(s) failed: first part; third part;") {
		t.Errorf("failed steps are not named:\n%s", out)
	}
	if out := run("run_optional \"first part\" true\n"); strings.Contains(out, "failed") {
		t.Errorf("a complete sync reports a failure:\n%s", out)
	}
}
