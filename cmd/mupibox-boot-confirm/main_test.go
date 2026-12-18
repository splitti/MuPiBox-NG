package main

import (
	"fmt"
	"mupibox/internal/updater"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSplitCommaList(t *testing.T) {
	got := splitCommaList("mupibox-ng.service,mupibox-system-agent.service")
	want := []string{"mupibox-ng.service", "mupibox-system-agent.service"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestSplitCommaListEmpty(t *testing.T) {
	if got := splitCommaList(""); len(got) != 0 {
		t.Fatalf("expected an empty list, got %v", got)
	}
}

// The run's own deadline decides whether a rollback still fits into it; it
// is only meaningful if systemd does not end the run earlier, and systemd
// must leave the reserve for recording the result and the reboot request.
func TestRunTimeoutMatchesUnitTimeout(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-boot-confirm.service"))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("TimeoutStartSec=%d\n", int((runTimeout+updater.BootConfirmShutdownReserve)/time.Second))
	if !strings.Contains(string(raw), want) {
		t.Fatalf("unit file, runTimeout and reserve disagree: want %q in the unit", strings.TrimSpace(want))
	}
}
