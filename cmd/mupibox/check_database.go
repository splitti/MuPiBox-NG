package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// checkDatabaseFile is -check-database: the updater and boot confirmation ask
// a release's backend for this, because they contain no SQLite. See
// updater.CheckDatabaseCopy for the exit codes. The caller sets the time limit.
func checkDatabaseFile(path string, stdout, stderr io.Writer) int {
	err := store.CheckDatabaseFile(context.Background(), path)
	if err == nil {
		fmt.Fprintln(stdout, updater.DatabaseCheckOK)
		return 0
	}
	fmt.Fprintln(stderr, err)
	if errors.Is(err, store.ErrDatabaseCorrupt) {
		return updater.DatabaseCheckCorruptExit
	}
	return 1
}
