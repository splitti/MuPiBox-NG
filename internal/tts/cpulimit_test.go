package tts

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCgroupCPULimiterWritesQuotaAndMovesPID(t *testing.T) {
	base := t.TempDir()
	l, err := NewCgroupCPULimiter(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Prepare(4242, 30); err != nil {
		t.Fatal(err)
	}
	quota, err := os.ReadFile(filepath.Join(base, "tts", "cpu.max"))
	if err != nil {
		t.Fatal(err)
	}
	if string(quota) != "30000 100000" {
		t.Fatalf("expected 30%% quota, got %q", quota)
	}
	procs, err := os.ReadFile(filepath.Join(base, "tts", "cgroup.procs"))
	if err != nil {
		t.Fatal(err)
	}
	if string(procs) != strconv.Itoa(4242) {
		t.Fatalf("expected pid written to cgroup.procs, got %q", procs)
	}
}

func TestCgroupCPULimiterFullPercentMeansNoLimit(t *testing.T) {
	l, err := NewCgroupCPULimiter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Prepare(1, 100); err != nil {
		t.Fatal(err)
	}
	quota, err := os.ReadFile(filepath.Join(l.groupPath, "cpu.max"))
	if err != nil {
		t.Fatal(err)
	}
	if string(quota) != "max" {
		t.Fatalf("expected unlimited quota for 100%%, got %q", quota)
	}
}

func TestNicePriorityLimiterRejectsInvalidPID(t *testing.T) {
	l := NewNicePriorityLimiter(nil)
	if err := l.Prepare(-1, 30); err == nil {
		t.Fatal("expected an error for an invalid pid")
	}
}

func TestDetectOwnCgroupPathReturnsAbsolutePathUnderSysFsCgroup(t *testing.T) {
	path, err := DetectOwnCgroupPath()
	if err != nil {
		t.Skipf("cgroup v2 not available in this test environment: %v", err)
	}
	if !filepath.IsAbs(path) || !strings.HasPrefix(path, "/sys/fs/cgroup/") {
		t.Fatalf("expected an absolute path under /sys/fs/cgroup, got %q", path)
	}
}

func TestNewAutoCPULimiterFallsBackWhenCgroupUnavailable(t *testing.T) {
	// A path that cannot exist as a cgroup (regular file blocking mkdir) forces the fallback.
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	limiter := NewAutoCPULimiter(filepath.Join(blocked, "cgroup-child"), nil)
	if _, ok := limiter.(*NicePriorityLimiter); !ok {
		t.Fatalf("expected fallback to NicePriorityLimiter, got %T", limiter)
	}
}

func TestCgroupCPULimiterUsesThreadedModeForDomainThreadedService(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "cgroup.type"), []byte("domain threaded"), 0644); err != nil {
		t.Fatal(err)
	}
	procRoot := t.TempDir()
	pid := 4242
	taskDir := filepath.Join(procRoot, strconv.Itoa(pid), "task")
	if err := os.MkdirAll(filepath.Join(taskDir, "4242"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(taskDir, "4243"), 0755); err != nil {
		t.Fatal(err)
	}
	l, err := NewCgroupCPULimiter(base)
	if err != nil {
		t.Fatal(err)
	}
	if !l.threaded {
		t.Fatal("expected threaded limiter")
	}
	l.procRoot = procRoot
	if err := l.Prepare(pid, 70); err != nil {
		t.Fatal(err)
	}
	gotType, err := os.ReadFile(filepath.Join(base, "tts", "cgroup.type"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotType) != "threaded" {
		t.Fatalf("cgroup.type=%q", gotType)
	}
	quota, err := os.ReadFile(filepath.Join(base, "tts", "cpu.max"))
	if err != nil {
		t.Fatal(err)
	}
	if string(quota) != "70000 100000" {
		t.Fatalf("quota=%q", quota)
	}
	thread, err := os.ReadFile(filepath.Join(base, "tts", "cgroup.threads"))
	if err != nil {
		t.Fatal(err)
	}
	if string(thread) != "4243" && string(thread) != "4242" {
		t.Fatalf("unexpected thread write %q", thread)
	}
}
