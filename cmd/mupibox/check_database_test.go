package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// TestMainProcess is not a test: TestCheckDatabaseFromTheUpdater starts this
// test binary as the backend of a release.
func TestMainProcess(t *testing.T) {
	if os.Getenv("MUPIBOX_TEST_MAIN") != "1" {
		t.Skip("helper process")
	}
	os.Args = append([]string{"mupibox"}, os.Args[slices.Index(os.Args, "--")+1:]...)
	flag.CommandLine = flag.NewFlagSet("mupibox", flag.ExitOnError)
	main()
	os.Exit(0)
}

// The updater contains no SQLite and asks the backend. Both sides of that
// contract, with a real database and a real process.
func TestCheckDatabaseFromTheUpdater(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "mupibox.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(root, "release")
	if err := os.MkdirAll(filepath.Join(release, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nMUPIBOX_TEST_MAIN=1 exec '%s' -test.run='^TestMainProcess$' -- \"$@\"\n", self)
	if err := os.WriteFile(filepath.Join(release, "bin", "mupibox"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := updater.CheckDatabaseCopy(ctx, path, release); err != nil {
		t.Fatalf("intact database: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 4096; i < 3*4096; i++ { // same size, valid header
		data[i] = 0xA5
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updater.CheckDatabaseCopy(ctx, path, release); !errors.Is(err, updater.ErrDatabaseCorrupt) {
		t.Fatalf("damaged database: %v", err)
	}
}
