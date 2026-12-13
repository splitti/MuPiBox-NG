package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestJournalArgsUseOnlyFixedSources(t *testing.T) {
	args, err := journalArgs("spotify", 0, -1, "warning")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-o json", "-n 500", "-b -1", "-p warning", "-u mupibox-soloist.service"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("%q misses %q", joined, want)
		}
	}
	bluetooth, err := journalArgs("bluetooth", 200, 0, "")
	if err != nil || !strings.Contains(strings.Join(bluetooth, " "), "-u bluetooth.service") {
		t.Fatalf("missing BlueZ controller diagnostics: %v %v", bluetooth, err)
	}
	audio, err := journalArgs("audio", 200, 0, "")
	if err != nil || !strings.Contains(strings.Join(audio, " "), "-u mupibox-sendspin-watchdog.service") {
		t.Fatalf("Sendspin recovery missing from diagnostic audio log: %v %v", audio, err)
	}
	for _, bad := range []struct {
		source, priority string
		boot             int
	}{{"--file=/etc/shadow", "", 0}, {"player", "0; rm", 0}, {"player", "", 3}} {
		if _, err := journalArgs(bad.source, 10, bad.boot, bad.priority); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestParseJournalRedactsAndDecodesBytes(t *testing.T) {
	out := strings.Join([]string{
		`{"__REALTIME_TIMESTAMP":"1760090000123456","PRIORITY":"3","_SYSTEMD_UNIT":"mupibox-ng.service","MESSAGE":"wifi connect failed psk=geheim"}`,
		`{"__REALTIME_TIMESTAMP":"1760090001000000","SYSLOG_IDENTIFIER":"kernel","MESSAGE":[104,105,255]}`,
		`not json`,
	}, "\n")
	got := parseJournal([]byte(out))
	want := []journalEntry{
		{Time: 1760090000123, Priority: 3, Source: "mupibox-ng", Message: "wifi connect failed psk=***"},
		{Time: 1760090001000, Priority: 6, Source: "kernel", Message: "hi?"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestReadJournalReportsMissingPreviousBoot(t *testing.T) {
	old := journalctl
	t.Cleanup(func() { journalctl = old })
	journalctl = func(context.Context, ...string) ([]byte, []byte, error) {
		return nil, []byte("Specifier '-1' out of range\n"), context.DeadlineExceeded
	}
	raw, err := readJournal(context.Background(), "player", 100, -1, "")
	if err != nil {
		t.Fatal(err)
	}
	var result journalResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Error != "Specifier '-1' out of range" || result.Entries == nil {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestJournalStorageStatus(t *testing.T) {
	dir := t.TempDir()
	oldStore, oldConf, oldLink := journalStoreDir, journalPersistentConf, journalLinkPath
	journalStoreDir, journalPersistentConf, journalLinkPath = filepath.Join(dir, "store"), filepath.Join(dir, "80.conf"), filepath.Join(dir, "journal")
	t.Cleanup(func() { journalStoreDir, journalPersistentConf, journalLinkPath = oldStore, oldConf, oldLink })

	raw, err := journalStorageStatus()
	if err != nil || raw != `{"enabled":false,"persistent":false,"linked":false,"usage_bytes":0,"limit_bytes":41943040}` {
		t.Fatalf("off: %s %v", raw, err)
	}
	os.MkdirAll(filepath.Join(journalStoreDir, "abc"), 0o755)
	os.WriteFile(filepath.Join(journalStoreDir, "abc", "system.journal"), make([]byte, 1000), 0o640)
	os.WriteFile(journalPersistentConf, []byte("[Journal]\n"), 0o644)
	os.Symlink(journalStoreDir, journalLinkPath)
	raw, _ = journalStorageStatus()
	if raw != `{"enabled":true,"persistent":true,"linked":true,"usage_bytes":1000,"limit_bytes":41943040}` {
		t.Fatalf("on: %s", raw)
	}

	var started []string
	oldStart := startJournalUnit
	startJournalUnit = func(_ context.Context, unit string) error { started = append(started, unit); return nil }
	t.Cleanup(func() { startJournalUnit = oldStart })
	setJournalStorage(context.Background(), false)
	setJournalStorage(context.Background(), true)
	if strings.Join(started, ",") != "mupibox-journal@disable.service,mupibox-journal@enable.service" {
		t.Fatalf("started %v", started)
	}
}
