package audioanalysis

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakePipeWire puts stand-ins for pw-record and pw-link in front of PATH.
// Both append their process ID to a file, so a test can see what is running.
func fakePipeWire(t *testing.T, record, link string) (records, links func() []int) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not available")
	}
	dir := t.TempDir()
	const present = `printf '%s\n' "mupibox_audio_bus:monitor_FL" "  |-> mupibox_analyzer:input_FL" "mupibox_audio_bus:monitor_FR" "  |-> mupibox_analyzer:input_FR"`
	if link == "" {
		link = present
	}
	for name, body := range map[string]string{"pw-record": record, "pw-link": link} {
		script := "#!/usr/bin/env bash\necho $$ >> " + filepath.Join(dir, name+".pids") + "\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	pids := func(name string) func() []int {
		return func() []int {
			raw, _ := os.ReadFile(filepath.Join(dir, name+".pids"))
			var out []int
			for _, field := range strings.Fields(string(raw)) {
				if pid, err := strconv.Atoi(field); err == nil {
					out = append(out, pid)
				}
			}
			return out
		}
	}
	return pids("pw-record"), pids("pw-link")
}

func running(pids []int) (alive int) {
	for _, pid := range pids {
		if syscall.Kill(pid, 0) == nil {
			alive++
		}
	}
	return alive
}

func startAnalyzer(t *testing.T, a *Analyzer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); a.Run(ctx) }()
	poll := make(chan struct{})
	go func() { // the visualizer
		defer close(poll)
		for ctx.Err() == nil {
			a.Snapshot()
			time.Sleep(10 * time.Millisecond)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-poll
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the analyzer does not end")
		}
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: " + what)
		}
	}
}

// One block of silence per loop, as fast as the reader takes it.
const recordSilence = "exec cat /dev/zero"

func TestAnalyzerEndsHangingCapture(t *testing.T) {
	for name, tools := range map[string][2]string{
		"no data after the start": {"exec sleep 600", ""},
		"data stops later":        {"head -c 65536 /dev/zero; exec sleep 600", ""},
		"linking hangs":           {recordSilence, "exec sleep 600"},
		"ignores SIGTERM":         {"trap '' TERM; while :; do sleep 0.1; done", ""},
	} {
		t.Run(name, func(t *testing.T) {
			records, links := fakePipeWire(t, tools[0], tools[1])
			a := New()
			a.firstBlock, a.nextBlock, a.stallPause = 400*time.Millisecond, 200*time.Millisecond, time.Hour
			startAnalyzer(t, a)
			waitFor(t, "capture start", func() bool { return len(records()) == 1 })
			waitFor(t, "end of the hanging capture", func() bool { return running(records()) == 0 && running(links()) == 0 })
			time.Sleep(100 * time.Millisecond)
			if n := len(records()); n != 1 {
				t.Errorf("%d captures: the next attempt must wait for the pause", n)
			}
			if a.Snapshot().Available {
				t.Error("a stalled capture must not count as available")
			}
		})
	}
}

func TestAnalyzerStallPauseGrowsAndResets(t *testing.T) {
	records, _ := fakePipeWire(t, "exec sleep 600", "")
	a := New()
	a.firstBlock, a.stallPause = 50*time.Millisecond, 20*time.Millisecond
	startAnalyzer(t, a)
	start := time.Now()
	waitFor(t, "fifth attempt", func() bool { return len(records()) >= 5 })
	// Four stalls of 50 ms with pauses of 20, 40, 80 and 160 ms.
	if took := time.Since(start); took < 450*time.Millisecond {
		t.Errorf("five attempts within %s, the pause does not grow", took)
	}

	fakePipeWire(t, recordSilence, "")
	b := New()
	b.stallPause = time.Hour
	b.demandAt.Store(time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	blocks := 0
	_ = b.capture(ctx, func() {
		b.demandAt.Store(time.Now().UnixNano())
		if blocks++; blocks > linkCheckBlocks {
			cancel()
		}
	})
	if b.stallPause != minStallPause {
		t.Errorf("pause after a working capture is %s, want %s", b.stallPause, minStallPause)
	}
}

func TestAnalyzerKeepsWorkingCapture(t *testing.T) {
	// Blocks arrive slower than on a real box, but within the limit.
	records, _ := fakePipeWire(t, "while head -c 16384 /dev/zero; do sleep 0.05; done", "")
	a := New()
	a.firstBlock, a.nextBlock = 2*time.Second, time.Second
	startAnalyzer(t, a)
	waitFor(t, "first block", func() bool { return a.Snapshot().Available })
	time.Sleep(1500 * time.Millisecond)
	if !a.Snapshot().Available || len(records()) != 1 || running(records()) != 1 {
		t.Errorf("a working capture was interrupted: %d captures", len(records()))
	}
}
