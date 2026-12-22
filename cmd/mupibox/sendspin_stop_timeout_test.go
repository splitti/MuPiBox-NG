package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// A player that is stuck in the audio system ignores SIGTERM. Without a limit
// of its own systemd waits 90 s, and every restart, standby and update with it.
func TestSendspinServiceBoundsItsStop(t *testing.T) {
	unit, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-sendspin.service"))
	if err != nil {
		t.Fatal(err)
	}
	limit := regexp.MustCompile(`(?m)^TimeoutStopSec=(\d+)$`).FindSubmatch(unit)
	if limit == nil {
		t.Fatal("mupibox-sendspin.service has no TimeoutStopSec")
	}
	if seconds, _ := strconv.Atoi(string(limit[1])); seconds < 5 || seconds > 20 {
		t.Fatalf("TimeoutStopSec=%d is outside of 5 to 20 s", seconds)
	}
}
