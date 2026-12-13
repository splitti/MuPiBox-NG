package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseSoloistBuild(t *testing.T) {
	version := "soloist 1.3.8.93 build 1790683310 (20260929) (g5c3a2053ac) (linux/aarch64)"
	build, ok := parseSoloistBuild(version)
	if !ok || build != 1790683310 {
		t.Fatalf("build=%d ok=%v", build, ok)
	}
	if _, ok := parseSoloistBuild("soloist broken"); ok {
		t.Fatal("invalid version unexpectedly produced a build")
	}
}

func TestInspectSoloistBuildCalculatesNinetyDayLifetime(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "soloist")
	script := "#!/bin/sh\necho 'soloist 1.3.8.93 build 1790683310 (20260929) (g5c3a2053ac) (linux/aarch64)'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	buildTime := time.Unix(1790683310, 0).UTC()
	status := inspectSoloistBuild(binary, buildTime.Add(10*24*time.Hour))
	if !status.Installed {
		t.Fatalf("expected installed status: %#v", status)
	}
	if status.DaysRemaining != 80 {
		t.Fatalf("days remaining=%d want 80", status.DaysRemaining)
	}
	if status.State != "waiting" {
		t.Fatalf("state=%q want waiting", status.State)
	}
	wantExpiry := buildTime.Add(90 * 24 * time.Hour).Format(time.RFC3339)
	if status.ExpiresAt != wantExpiry {
		t.Fatalf("expires=%q want %q", status.ExpiresAt, wantExpiry)
	}

	status = inspectSoloistBuild(binary, buildTime.Add(77*24*time.Hour))
	if status.DaysRemaining != 13 || status.State != "update_window" {
		t.Fatalf("13-day status=%#v", status)
	}
}

func TestInspectSoloistBuildShowsExpiredBuild(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "soloist")
	script := "#!/bin/sh\necho 'soloist 1.0 build 1790683310 (linux/aarch64)'\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	buildTime := time.Unix(1790683310, 0).UTC()
	status := inspectSoloistBuild(binary, buildTime.Add(91*24*time.Hour))
	if status.DaysRemaining != -1 || status.State != "update_window" {
		t.Fatalf("expired status=%#v", status)
	}
}
