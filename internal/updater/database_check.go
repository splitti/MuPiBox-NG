package updater

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The updater and boot confirmation are built without SQLite. The database
// check therefore runs in a release's own backend binary:
//
//	bin/mupibox -check-database <file>
//
// prints DatabaseCheckOK and exits 0 for an intact database, and exits with
// DatabaseCheckCorruptExit for a damaged one. Everything else (a release
// without the option exits 2, a crash, a timeout) means "not determined".
const (
	DatabaseCheckOK          = "database integrity: ok"
	DatabaseCheckCorruptExit = 3
)

// ErrDatabaseCorrupt means the database was read and is damaged.
var ErrDatabaseCorrupt = errors.New("database is damaged")

// checkDatabase is the check the updater uses; a test seam, because most
// tests use plain text as database content.
var checkDatabase = CheckDatabaseCopy

// CheckDatabaseCopy checks a database copy that nothing else uses. The result
// is nil (intact), ErrDatabaseCorrupt, or another error if the integrity could
// not be determined. The releases are asked in order until one can tell.
func CheckDatabaseCopy(ctx context.Context, path string, releaseDirs ...string) error {
	if err := checkDatabaseHeader(path); err != nil {
		return err
	}
	undetermined := errors.New("no release to check it with")
	for _, dir := range releaseDirs {
		if dir == "" {
			continue
		}
		err := runDatabaseCheck(ctx, filepath.Join(dir, "bin", "mupibox"), path)
		if err == nil || errors.Is(err, ErrDatabaseCorrupt) {
			return err
		}
		undetermined = err
	}
	return fmt.Errorf("database integrity not determined: %w", undetermined)
}

func runDatabaseCheck(ctx context.Context, binary, path string) error {
	cmd := exec.CommandContext(ctx, binary, "-check-database", path)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s: %w", binary, ctxErr)
	}
	var exit *exec.ExitError
	switch {
	case err == nil && strings.TrimSpace(stdout.String()) == DatabaseCheckOK:
		return nil
	case err == nil:
		return fmt.Errorf("%s: unexpected answer", binary)
	case errors.As(err, &exit) && exit.ExitCode() == DatabaseCheckCorruptExit:
		return fmt.Errorf("%w: %s", ErrDatabaseCorrupt, lastLine(stderr.String()))
	}
	return fmt.Errorf("%s: %w: %s", binary, err, lastLine(stderr.String()))
}

// lastLine: the backend may log before it reports the result.
func lastLine(s string) string {
	s = strings.TrimSpace(s)
	s = s[strings.LastIndexByte(s, '\n')+1:]
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// checkDatabaseHeader finds an empty, foreign or truncated file without
// SQLite, so this much is certain even if no release can run the full check.
func checkDatabaseHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	header := make([]byte, 100)
	if _, err := io.ReadFull(f, header); err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: only %d bytes", ErrDatabaseCorrupt, info.Size())
	} else if err != nil {
		return err
	}
	if string(header[:16]) != "SQLite format 3\x00" {
		return fmt.Errorf("%w: not an SQLite database", ErrDatabaseCorrupt)
	}
	// With a journal or WAL next to it the file itself may be behind.
	for _, suffix := range sqliteSidecars {
		if st, err := os.Stat(path + suffix); err == nil && st.Size() > 0 {
			return nil
		}
	}
	pageSize := int64(binary.BigEndian.Uint16(header[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	pages := int64(binary.BigEndian.Uint32(header[28:32]))
	// The page count is valid only if both change counters agree.
	if bytes.Equal(header[24:28], header[92:96]) && info.Size() < pages*pageSize {
		return fmt.Errorf("%w: %d of %d bytes", ErrDatabaseCorrupt, info.Size(), pages*pageSize)
	}
	return nil
}
