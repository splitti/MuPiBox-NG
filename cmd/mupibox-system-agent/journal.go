package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"mupibox/internal/logredact"
)

// Journal excerpts for the admin page: the backend runs without journal
// access, so the agent reads a fixed set of sources (never arbitrary
// journalctl arguments) and redacts credentials before anything leaves the
// box.

var journalSources = map[string][]string{
	"player":  {"-u", "mupibox-ng.service"},
	"ui":      {"-u", "mupibox-ui.service", "-u", "mupibox-splash.service", "-u", "mupibox-ui-watchdog.service"},
	"spotify": {"-u", "mupibox-soloist.service", "-u", "mupibox-spotify.service", "-u", "mupibox-soloist-update@*"},
	"audio":   {"-u", "mupibox-pipewire.service", "-u", "mupibox-wireplumber.service", "-u", "mupibox-audio-bus.service", "-u", "mupibox-sendspin.service", "-u", "mupibox-sendspin-watchdog.service"},
	// BlueZ pairing errors and older Xbox controller HID failures. Fixed
	// allowlist: users never supply arbitrary journalctl arguments.
	"bluetooth": {"-u", "bluetooth.service"},
	"agent":     {"-u", "mupibox-system-agent.service"},
	"update":    {"-u", "mupibox-artifact-update@*", "-u", "mupibox-update@*", "-u", "mupibox-boot-confirm.service", "-u", "mupibox-runtime-dependencies-sync.service", "-u", "mupibox-update-display.service"},
	"network":   {"-u", "wpa_supplicant*", "-u", "networking.service", "-u", "ifup@*", "-u", "dhcpcd.service", "-u", "systemd-networkd.service"},
	"kernel":    {"-k"},
	"mupibox":   {"-u", "mupibox-*"},
	"system":    {},
}

var journalPriorities = map[string]bool{"": true, "err": true, "warning": true, "notice": true, "info": true, "debug": true}

type journalEntry struct {
	Time     int64  `json:"t"` // unix milliseconds
	Priority int    `json:"p"`
	Source   string `json:"s"`
	Message  string `json:"m"`
}

type journalResult struct {
	Entries    []journalEntry `json:"entries"`
	Persistent bool           `json:"persistent"`
	Error      string         `json:"error,omitempty"`
}

var journalctl = func(ctx context.Context, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.Bytes(), err
}

func journalArgs(source string, lines, boot int, priority string) ([]string, error) {
	units, ok := journalSources[source]
	if !ok {
		return nil, errors.New("unknown log source")
	}
	if !journalPriorities[priority] {
		return nil, errors.New("invalid priority")
	}
	if lines < 1 || lines > 5000 {
		lines = 500
	}
	if boot != 0 && boot != -1 {
		return nil, errors.New("invalid boot")
	}
	args := []string{"--no-pager", "-o", "json", "--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT,SYSLOG_IDENTIFIER", "-n", strconv.Itoa(lines), "-b", strconv.Itoa(boot)}
	if priority != "" {
		args = append(args, "-p", priority)
	}
	return append(args, units...), nil
}

// journalMessage decodes MESSAGE, which journald exports as a byte array
// when it is not valid UTF-8.
func journalMessage(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var bytesValue []byte
	var ints []int
	if json.Unmarshal(raw, &ints) == nil {
		bytesValue = make([]byte, len(ints))
		for i, v := range ints {
			bytesValue[i] = byte(v)
		}
		return strings.ToValidUTF8(string(bytesValue), "?")
	}
	return ""
}

func parseJournal(out []byte) []journalEntry {
	entries := []journalEntry{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var fields map[string]json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &fields) != nil {
			continue
		}
		str := func(key string) string {
			var value string
			_ = json.Unmarshal(fields[key], &value)
			return value
		}
		usec, _ := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64)
		priority, err := strconv.Atoi(str("PRIORITY"))
		if err != nil {
			priority = 6
		}
		source := strings.TrimSuffix(str("_SYSTEMD_UNIT"), ".service")
		if source == "" {
			source = str("SYSLOG_IDENTIFIER")
		}
		message := journalMessage(fields["MESSAGE"])
		if len(message) > 4000 {
			message = message[:4000] + " …"
		}
		entries = append(entries, journalEntry{Time: usec / 1000, Priority: priority, Source: source, Message: logredact.Line(message)})
	}
	return entries
}

func readJournal(ctx context.Context, source string, lines, boot int, priority string) (string, error) {
	args, err := journalArgs(source, lines, boot, priority)
	if err != nil {
		return "", err
	}
	result := journalResult{Entries: []journalEntry{}}
	if info, err := os.Stat("/var/log/journal"); err == nil && info.IsDir() {
		if entries, _ := os.ReadDir("/var/log/journal"); len(entries) > 0 {
			result.Persistent = true
		}
	}
	out, stderr, err := journalctl(ctx, args...)
	if err != nil {
		// journalctl -b -1 without an earlier boot (journal in RAM).
		result.Error = strings.TrimSpace(string(stderr))
		if result.Error == "" {
			result.Error = err.Error()
		}
	} else {
		result.Entries = parseJournal(out)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("encode journal: %w", err)
	}
	return string(raw), nil
}

// Persistent journal (Admin switch): the host change itself runs in
// mupibox-journal@enable|disable.service -- the agent's sandbox keeps /var
// read-only, and /var/log/journal has to become a symlink there.
var (
	journalStoreDir       = "/var/lib/mupibox-journal"
	journalPersistentConf = "/etc/systemd/journald.conf.d/80-mupibox-persistent.conf"
	journalLinkPath       = "/var/log/journal"
	startJournalUnit      = func(ctx context.Context, unit string) error {
		return runCommand(ctx, "systemctl", "start", unit)
	}
)

type journalStorage struct {
	Enabled    bool  `json:"enabled"`     // MuPiBox's journald drop-in is present
	Persistent bool  `json:"persistent"`  // journald writes below /var/log/journal
	Linked     bool  `json:"linked"`      // /var/log/journal points to the store (survives RAMlog)
	UsageBytes int64 `json:"usage_bytes"` // size of the store
	LimitBytes int64 `json:"limit_bytes"`
}

func journalStorageStatus() (string, error) {
	status := journalStorage{LimitBytes: 40 << 20}
	_, err := os.Stat(journalPersistentConf)
	status.Enabled = err == nil
	if target, err := os.Readlink(journalLinkPath); err == nil && target == journalStoreDir {
		status.Linked = true
	}
	if entries, err := os.ReadDir(journalLinkPath); err == nil && len(entries) > 0 {
		status.Persistent = true
	}
	_ = filepath.WalkDir(journalStoreDir, func(_ string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				status.UsageBytes += info.Size()
			}
		}
		return nil
	})
	raw, err := json.Marshal(status)
	return string(raw), err
}

func setJournalStorage(ctx context.Context, enabled bool) (string, error) {
	unit := "mupibox-journal@disable.service"
	if enabled {
		unit = "mupibox-journal@enable.service"
	}
	if err := startJournalUnit(ctx, unit); err != nil {
		return "", err
	}
	return journalStorageStatus()
}
