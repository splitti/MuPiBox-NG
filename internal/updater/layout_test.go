package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayoutEnsureRootCreatesSkeleton(t *testing.T) {
	root := t.TempDir()
	l := Layout{Root: filepath.Join(root, "mupibox")}
	if err := l.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{l.Root, l.ReleasesDir(), filepath.Join(l.Root, "staging")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("expected directory %s to exist", dir)
		}
	}
}

func TestLayoutRejectsUnsafeVersionStrings(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	for _, bad := range []string{"../escape", "a/b", "", ".hidden", "with space"} {
		if _, err := l.ReleaseDir(bad); err == nil {
			t.Errorf("expected ReleaseDir(%q) to be rejected", bad)
		}
	}
}

func TestLayoutActivateAndCurrentVersion(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	if err := l.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	if v, err := l.CurrentVersion(); err != nil || v != "" {
		t.Fatalf("expected no current version before any activation, got %q err %v", v, err)
	}

	dir1, _ := l.ReleaseDir("0.1.0-alpha.1")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatal(err)
	}
	prev, err := l.Activate("0.1.0-alpha.1")
	if err != nil {
		t.Fatal(err)
	}
	if prev != "" {
		t.Fatalf("expected no previous version on first activation, got %q", prev)
	}
	if v, err := l.CurrentVersion(); err != nil || v != "0.1.0-alpha.1" {
		t.Fatalf("expected current version 0.1.0-alpha.1, got %q err %v", v, err)
	}

	dir2, _ := l.ReleaseDir("0.1.0-alpha.2")
	if err := os.MkdirAll(dir2, 0755); err != nil {
		t.Fatal(err)
	}
	prev, err = l.Activate("0.1.0-alpha.2")
	if err != nil {
		t.Fatal(err)
	}
	if prev != "0.1.0-alpha.1" {
		t.Fatalf("expected previous version 0.1.0-alpha.1, got %q", prev)
	}
	if v, _ := l.CurrentVersion(); v != "0.1.0-alpha.2" {
		t.Fatalf("expected current version 0.1.0-alpha.2, got %q", v)
	}

	// Rollback: activating the earlier release again must work cleanly.
	if _, err := l.Activate("0.1.0-alpha.1"); err != nil {
		t.Fatal(err)
	}
	if v, _ := l.CurrentVersion(); v != "0.1.0-alpha.1" {
		t.Fatalf("expected rollback to 0.1.0-alpha.1, got %q", v)
	}
}

func TestLayoutActivateRejectsUnstagedRelease(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	if err := l.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Activate("0.1.0-alpha.9"); err == nil {
		t.Fatal("expected an error activating a release that was never staged")
	}
}
