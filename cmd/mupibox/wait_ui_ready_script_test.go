package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runWaitUIReady runs scripts/wait-ui-ready.sh with a counting journalctl
// stub and returns how long it took and how often it read the journal.
func runWaitUIReady(t *testing.T, marker string, journalHasReady bool, createAfter time.Duration) (time.Duration, int) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "journalctl.calls")
	body := "#!/bin/sh\necho x >>" + calls + "\n"
	if journalHasReady {
		body += "echo 'mupibox[1]: MUPIBOX_UI_READY'\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "journalctl"), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "wait-ui-ready.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "MUPIBOX_UI_READY_FILE="+marker)
	if createAfter > 0 {
		timer := time.AfterFunc(createAfter, func() { _ = os.WriteFile(marker, nil, 0o644) })
		defer timer.Stop()
	}
	start := time.Now()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wait-ui-ready.sh failed: %v\n%s", err, out)
	}
	elapsed := time.Since(start)
	raw, _ := os.ReadFile(calls)
	return elapsed, strings.Count(string(raw), "\n")
}

func TestWaitUIReadyUsesRuntimeMarker(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real wait script")
	}
	t.Run("marker present", func(t *testing.T) {
		t.Parallel()
		marker := filepath.Join(t.TempDir(), "ui-ready")
		if err := os.WriteFile(marker, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		elapsed, reads := runWaitUIReady(t, marker, false, 0)
		if elapsed > time.Second || reads != 0 {
			t.Fatalf("took %s with %d journal reads, want an immediate return without reads", elapsed, reads)
		}
	})
	t.Run("marker appears while waiting", func(t *testing.T) {
		t.Parallel()
		marker := filepath.Join(t.TempDir(), "ui-ready")
		elapsed, reads := runWaitUIReady(t, marker, false, 300*time.Millisecond)
		if elapsed > 2*time.Second || reads > 1 {
			t.Fatalf("took %s with %d journal reads", elapsed, reads)
		}
	})
	t.Run("backend without marker logs ready", func(t *testing.T) {
		t.Parallel()
		elapsed, reads := runWaitUIReady(t, filepath.Join(t.TempDir(), "ui-ready"), true, 0)
		if elapsed > time.Second || reads != 1 {
			t.Fatalf("journal fallback: took %s with %d reads", elapsed, reads)
		}
	})
	t.Run("UI never ready", func(t *testing.T) {
		t.Parallel()
		elapsed, reads := runWaitUIReady(t, filepath.Join(t.TempDir(), "ui-ready"), false, 0)
		if elapsed < 4*time.Second || elapsed > 10*time.Second {
			t.Fatalf("a broken UI must delay boot services about 5 s, took %s", elapsed)
		}
		if reads > 5 {
			t.Fatalf("%d journal reads while waiting, want at most one per second", reads)
		}
	})
}

// The backend writes the marker into the runtime directory systemd creates
// for mupibox-ng.service; the wait script looks for the same file.
func TestUIReadyMarkerPathMatchesUnitAndScript(t *testing.T) {
	unit, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ng.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RuntimeDirectory=" + filepath.Base(filepath.Dir(uiReadyMarkerPath)) + "\n", "RuntimeDirectoryPreserve=yes\n"} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("mupibox-ng.service lacks %q", strings.TrimSpace(want))
		}
	}
	if filepath.Dir(filepath.Dir(uiReadyMarkerPath)) != "/run" {
		t.Fatalf("marker %s is not in a runtime directory", uiReadyMarkerPath)
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "wait-ui-ready.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "${MUPIBOX_UI_READY_FILE:-"+uiReadyMarkerPath+"}") {
		t.Fatalf("wait-ui-ready.sh does not default to %s", uiReadyMarkerPath)
	}
}
