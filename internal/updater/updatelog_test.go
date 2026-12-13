package updater

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenUpdateLogAppendsToTheWrapperLog(t *testing.T) {
	dir := t.TempDir()
	name := UpdateLogName(time.Date(2026, 10, 10, 10, 31, 2, 0, time.Local), "0.1.0-test.14")
	os.WriteFile(filepath.Join(dir, name), []byte("wrapper\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "current"), []byte(name+"\n"), 0o640)

	file, err := OpenUpdateLog(dir, "0.1.0-test.14")
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString("boot-confirm\n")
	file.Close()
	if raw, _ := os.ReadFile(filepath.Join(dir, name)); string(raw) != "wrapper\nboot-confirm\n" {
		t.Fatalf("%q", raw)
	}

	// Another version (terminal update, older wrapper): a new log.
	file, err = OpenUpdateLog(dir, "0.1.0-test.15")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	pointer, _ := os.ReadFile(filepath.Join(dir, "current"))
	if !strings.HasSuffix(strings.TrimSpace(string(pointer)), "-0.1.0-test.15.log") {
		t.Fatalf("pointer %q", pointer)
	}
}

func TestPruneUpdateLogsKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		os.WriteFile(filepath.Join(dir, UpdateLogName(time.Date(2026, 10, 1+i, 0, 0, 0, 0, time.Local), "v")), nil, 0o640)
	}
	PruneUpdateLogs(dir, 15)
	names, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(names) != 15 || !strings.Contains(names[0], "20261006") {
		t.Fatalf("%d %v", len(names), names[0])
	}
}

func TestEngineLogsStageChangesOnce(t *testing.T) {
	var buf bytes.Buffer
	e := &Engine{Log: &buf}
	progress := 10
	e.writeStatus(StateRunning, StageDownloading, "v", "test", "downloading x", "")
	e.writeStatusProgress(StateRunning, StageDownloading, "v", "test", "downloading x", "", &progress)
	e.writeStatus(StateFailed, StageVerifying, "v", "test", "verifying", "checksum mismatch")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "update: downloading (running)") || !strings.Contains(lines[1], "(failed) verifying ERROR: checksum mismatch") {
		t.Fatalf("%q", buf.String())
	}
}
