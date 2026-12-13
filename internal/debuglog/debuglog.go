// Package debuglog is the switchable verbose log (Admin: Maintenance ->
// Logs). Normal messages always go to the journal; debug lines only while
// the switch is on, and it switches itself off at a deadline so a forgotten
// switch cannot fill the journal.
package debuglog

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/url"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"mupibox/internal/logredact"
)

var until atomic.Int64 // unix nanoseconds, 0 = off

// Enabled reports whether debug logging is on right now.
func Enabled() bool {
	deadline := until.Load()
	return deadline != 0 && time.Now().UnixNano() < deadline
}

// Until is the deadline, zero when off or expired.
func Until() time.Time {
	if !Enabled() {
		return time.Time{}
	}
	return time.Unix(0, until.Load())
}

// SetUntil switches debug logging on until deadline; a zero or past
// deadline switches it off.
func SetUntil(deadline time.Time) {
	if deadline.IsZero() || !deadline.After(time.Now()) {
		until.Store(0)
		return
	}
	until.Store(deadline.UnixNano())
}

// Printf logs a redacted "debug:" line while debug logging is on.
func Printf(format string, args ...any) {
	if !Enabled() {
		return
	}
	log.Print(logredact.Line("debug: " + fmt.Sprintf(format, args...)))
}

// URL shortens a stream URL for the log: scheme, host and path only; query
// strings and user info often carry tokens (Jellyfin api_key, signed URLs).
func URL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	short := parsed.Scheme + "://" + parsed.Host + parsed.Path
	if parsed.RawQuery != "" {
		short += "?…"
	}
	return short
}

var urlQuery = regexp.MustCompile(`(https?://[^\s?"']+)\?[^\s"']*`)

// Line redacts one line of external program output (mpv) for the log.
func Line(line string) string {
	return logredact.Line(urlQuery.ReplaceAllString(line, "$1?…"))
}

// Writer passes a program's output line by line, redacted, to w.
type Writer struct {
	mu      sync.Mutex
	w       io.Writer
	pending []byte
}

func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

func (d *Writer) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = append(d.pending, p...)
	for {
		i := bytes.IndexByte(d.pending, '\n')
		if i < 0 {
			break
		}
		_, _ = io.WriteString(d.w, Line(string(d.pending[:i]))+"\n")
		d.pending = d.pending[i+1:]
	}
	if len(d.pending) > 64*1024 {
		_, _ = io.WriteString(d.w, Line(string(d.pending))+"\n")
		d.pending = d.pending[:0]
	}
	return len(p), nil
}
