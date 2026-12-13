package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/bootconfig"
	"mupibox/internal/mupihat"
	"mupibox/internal/onoffshim"
)

func TestEnsureUpdateStateDirRepairsGroupWriteMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "updates")
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := ensureUpdateStateDir(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0770 {
		t.Fatalf("update state dir mode=%#o, want %#o", got, os.FileMode(0770))
	}
}

func TestBuildAccountCredentialInput(t *testing.T) {
	input, accounts, err := buildAccountCredentialInput([]string{"root", "dietpi", "root"}, "new-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	if input != "root:new-pass-123\ndietpi:new-pass-123\n" {
		t.Fatalf("unexpected credential input %q", input)
	}
	if len(accounts) != 2 || accounts[0] != "root" || accounts[1] != "dietpi" {
		t.Fatalf("unexpected normalized accounts %#v", accounts)
	}
	for _, tc := range []struct {
		accounts []string
		secret   string
	}{
		{[]string{"root"}, "short"},
		{[]string{"admin"}, "valid-pass-123"},
		{[]string{}, "valid-pass-123"},
		{[]string{"root"}, "bad:password"},
		{[]string{"root"}, "bad\npassword"},
	} {
		if _, _, err := buildAccountCredentialInput(tc.accounts, tc.secret); err == nil {
			t.Fatalf("expected rejection for accounts=%#v secret=%q", tc.accounts, tc.secret)
		}
	}
}

func TestHostnameLabelValidation(t *testing.T) {
	valid := []string{"mupibox", "MuPiBox-Demo", "mupibox-wohnzimmer", "a", "mupibox123", strings.Repeat("a", 63)}
	for _, name := range valid {
		if !hostnameLabel.MatchString(name) {
			t.Errorf("expected %q to be accepted as a valid hostname label", name)
		}
	}
	invalid := []string{
		"", "-mupibox", "mupibox-", "mupi box", "mupibox.local", "mupi_box",
		"mupibox;rm -rf /", "mupibox`whoami`", "mupi$(box)", strings.Repeat("a", 64),
	}
	for _, name := range invalid {
		if hostnameLabel.MatchString(name) {
			t.Errorf("expected %q to be rejected as an invalid hostname label", name)
		}
	}
}

func TestSyncHostsHostnameRepairsAndDeduplicates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	original := "127.0.0.1 localhost\n127.0.1.1 mupibox\n192.168.249.10 nas\n127.0.1.1 stale-name\n::1 localhost ip6-localhost\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := syncHostsHostname(path, "mupibox-development")
	if err != nil || !changed {
		t.Fatalf("expected hosts repair: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Count(content, "127.0.1.1") != 1 {
		t.Fatalf("expected one canonical 127.0.1.1 entry, got: %s", content)
	}
	if !strings.Contains(content, "127.0.1.1\tmupibox-development\n") {
		t.Fatalf("new hostname missing from hosts: %s", content)
	}
	if !strings.Contains(content, "192.168.249.10 nas\n") || !strings.Contains(content, "::1 localhost ip6-localhost\n") {
		t.Fatalf("unrelated hosts entries were modified: %s", content)
	}
	changed, err = syncHostsHostname(path, "mupibox-development")
	if err != nil || changed {
		t.Fatalf("second hosts sync must be idempotent: changed=%v err=%v", changed, err)
	}
}

func TestSyncHostsHostnameAddsMissingSelfEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1 localhost\n::1 localhost\n"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := syncHostsHostname(path, "mupibox-kids")
	if err != nil || !changed {
		t.Fatalf("expected missing self entry to be added: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "127.0.1.1\tmupibox-kids\n") {
		t.Fatalf("self entry not added: %s", raw)
	}
}

func TestSyncDietPiHostnameUpdatesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dietpi.txt")
	original := "# setup\nAUTO_SETUP_NET_HOSTNAME=mupibox\nAUTO_SETUP_KEYBOARD_LAYOUT=de\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := syncDietPiHostname(path, "mupibox-development")
	if err != nil || !changed {
		t.Fatalf("expected DietPi hostname update: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	content := string(raw)
	if !strings.Contains(content, "AUTO_SETUP_NET_HOSTNAME=mupibox-development\n") {
		t.Fatalf("DietPi hostname not updated: %s", content)
	}
	if !strings.Contains(content, "AUTO_SETUP_KEYBOARD_LAYOUT=de\n") {
		t.Fatalf("unrelated DietPi config changed: %s", content)
	}
	changed, err = syncDietPiHostname(path, "mupibox-development")
	if err != nil || changed {
		t.Fatalf("second DietPi sync must be idempotent: changed=%v err=%v", changed, err)
	}
}

func TestSyncDietPiHostnameMissingFileIsOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dietpi.txt")
	changed, err := syncDietPiHostname(path, "mupibox")
	if err != nil || changed {
		t.Fatalf("non-DietPi systems must be accepted: changed=%v err=%v", changed, err)
	}
}

func TestSyncDietPiTimezoneUpdatesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dietpi.txt")
	original := "AUTO_SETUP_TIMEZONE=UTC\nAUTO_SETUP_KEYBOARD_LAYOUT=de\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := syncDietPiTimezone(path, "Europe/Berlin")
	if err != nil || !changed {
		t.Fatalf("expected DietPi timezone update: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(path)
	content := string(raw)
	if !strings.Contains(content, "AUTO_SETUP_TIMEZONE=Europe/Berlin\n") {
		t.Fatalf("DietPi timezone not updated: %s", content)
	}
	if !strings.Contains(content, "AUTO_SETUP_KEYBOARD_LAYOUT=de\n") {
		t.Fatalf("unrelated DietPi config changed: %s", content)
	}
	changed, err = syncDietPiTimezone(path, "Europe/Berlin")
	if err != nil || changed {
		t.Fatalf("second DietPi timezone sync must be idempotent: changed=%v err=%v", changed, err)
	}
}

func TestSyncDietPiTimezoneMissingFileIsOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dietpi.txt")
	changed, err := syncDietPiTimezone(path, "Europe/Berlin")
	if err != nil || changed {
		t.Fatalf("non-DietPi systems must be accepted: changed=%v err=%v", changed, err)
	}
}

func TestManifestSourceURLValidation(t *testing.T) {
	valid := []string{
		"https://example.com/manifest.json",
		"https://example.com/path/to/manifest.json?x=1",
		"file:///opt/mupibox-releases/manifest.json",
	}
	for _, source := range valid {
		if !manifestSourceURL.MatchString(source) {
			t.Errorf("expected %q to be accepted as a valid manifest source", source)
		}
	}
	invalid := []string{
		"", "http://example.com/manifest.json", "ftp://example.com/manifest.json",
		"file:///opt/x;rm -rf /", "https://example.com/`whoami`",
		"javascript:alert(1)", "file://../../etc/passwd",
	}
	for _, source := range invalid {
		if manifestSourceURL.MatchString(source) {
			t.Errorf("expected %q to be rejected as an invalid manifest source", source)
		}
	}
}

func TestUpdateChannelNameValidation(t *testing.T) {
	for _, channel := range []string{"auto", "stable", "alpha", "test", "development"} {
		if !updateChannelName.MatchString(channel) {
			t.Errorf("expected %q to be accepted as a valid channel", channel)
		}
	}
	for _, channel := range []string{"", "nightly", "Alpha", "stable;rm -rf /"} {
		if updateChannelName.MatchString(channel) {
			t.Errorf("expected %q to be rejected as an invalid channel", channel)
		}
	}
}

func TestActiveSwap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "swaps")
	header := "Filename\tType\tSize\tUsed\tPriority\n"
	if err := os.WriteFile(path, []byte(header), 0600); err != nil {
		t.Fatal(err)
	}
	active, err := activeSwap(path)
	if err != nil || active {
		t.Fatalf("header-only swap table: active=%t err=%v", active, err)
	}
	if err = os.WriteFile(path, []byte(header+"/swapfile file 1024 0 -2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	active, err = activeSwap(path)
	if err != nil || !active {
		t.Fatalf("active swap table: active=%t err=%v", active, err)
	}
}

func TestActiveDRMCard(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := activeDRMCard(dir); err == nil {
		t.Fatal("expected error when no connector is present")
	}
	write("card0-HDMI-A-1/enabled", "disabled\n")
	if _, err := activeDRMCard(dir); err == nil {
		t.Fatal("expected error when no connector is enabled")
	}
	write("card1-DSI-1/enabled", "enabled\n")
	card, err := activeDRMCard(dir)
	if err != nil {
		t.Fatal(err)
	}
	if card != "/dev/dri/card1" {
		t.Fatalf("got %s, want /dev/dri/card1", card)
	}
}

func TestSetInitialTurbo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("# Raspberry Pi\n#initial_turbo=20\ndtoverlay=vc4-kms-v3d\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := setInitialTurbo(path, 30); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "initial_turbo=") != 1 || !strings.Contains(string(raw), "initial_turbo=30") {
		t.Fatalf("unexpected config: %s", raw)
	}
	if err = setInitialTurbo(path, 61); err == nil {
		t.Fatal("accepted invalid initial turbo duration")
	}
}

func TestSetMuPiHATAudioBlockAddsAndRemovesOnlyItsOwnLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "# Raspberry Pi\ndtparam=audio=off\ndtoverlay=vc4-kms-v3d,noaudio\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	changed, err := setMuPiHATAudioBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected the first enable to change the file: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, mupihatAudioBeginMarker) || !strings.Contains(content, "dtoverlay=max98357a,sdmode-pin=16") || !strings.Contains(content, "dtoverlay=i2s-mmap") || !strings.Contains(content, mupihatAudioEndMarker) {
		t.Fatalf("expected the managed block to be present: %s", content)
	}
	if !strings.Contains(content, "dtparam=audio=off") || !strings.Contains(content, "dtoverlay=vc4-kms-v3d,noaudio") {
		t.Fatalf("existing unrelated lines must survive untouched: %s", content)
	}

	// Re-enabling with the same state must be a no-op (idempotent), never
	// duplicating the overlay lines.
	changed, err = setMuPiHATAudioBlock(path, true)
	if err != nil || changed {
		t.Fatalf("expected re-enabling to be a no-op: changed=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Count(string(raw), "dtoverlay=max98357a,sdmode-pin=16") != 1 {
		t.Fatalf("overlay line must not be duplicated: %s", raw)
	}

	// Disabling removes exactly the managed block, nothing else.
	changed, err = setMuPiHATAudioBlock(path, false)
	if err != nil || !changed {
		t.Fatalf("expected disabling to change the file: changed=%v err=%v", changed, err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("disabling must restore the file to its original unrelated content, got: %s", raw)
	}

	// Disabling again (already absent) must be a no-op.
	changed, err = setMuPiHATAudioBlock(path, false)
	if err != nil || changed {
		t.Fatalf("expected disabling an already-absent block to be a no-op: changed=%v err=%v", changed, err)
	}
}

// Phase 11 hardware-acceptance FINAL CORRECTNESS round, §1: unlike
// config.txt, /etc/asound.conf is not guaranteed to already exist --
// enabling on a genuinely missing file must create it fresh with just the
// managed block.
func TestSetMuPiHATAsoundBlockCreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "asound.conf")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s to not exist yet", path)
	}

	changed, err := setMuPiHATAsoundBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected creating a missing file to change it: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, mupihatAsoundBeginMarker) || !strings.Contains(content, "defaults.pcm.dmix.rate 44100") || !strings.Contains(content, mupihatAsoundEndMarker) {
		t.Fatalf("expected the managed rate block to be present: %s", content)
	}
}

func TestSetMuPiHATAsoundBlockAddsAndRemovesOnlyItsOwnLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "asound.conf")
	original := "pcm.!default {\n\ttype hw\n\tcard 0\n\tdevice 0\n}\n\nctl.!default {\n\ttype hw\n\tcard 0\n}\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	changed, err := setMuPiHATAsoundBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected the first enable to change the file: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "defaults.pcm.dmix.rate 44100") {
		t.Fatalf("expected the rate line to be present: %s", content)
	}
	if !strings.Contains(content, "pcm.!default") || !strings.Contains(content, "ctl.!default") {
		t.Fatalf("existing unrelated lines must survive untouched: %s", content)
	}

	// Idempotent re-enable.
	changed, err = setMuPiHATAsoundBlock(path, true)
	if err != nil || changed {
		t.Fatalf("expected re-enabling to be a no-op: changed=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Count(string(raw), "defaults.pcm.dmix.rate 44100") != 1 {
		t.Fatalf("rate line must not be duplicated: %s", raw)
	}

	// Disabling removes exactly the managed block.
	changed, err = setMuPiHATAsoundBlock(path, false)
	if err != nil || !changed {
		t.Fatalf("expected disabling to change the file: changed=%v err=%v", changed, err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("disabling must restore the file to its original unrelated content, got: %q", raw)
	}

	// Disabling again (already absent) is a no-op.
	changed, err = setMuPiHATAsoundBlock(path, false)
	if err != nil || changed {
		t.Fatalf("expected disabling an already-absent block to be a no-op: changed=%v err=%v", changed, err)
	}
}

func TestSetMuPiHATAudioBlockPreservesForeignContentAroundIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=i2c_arm=on\n"+mupihatAudioBeginMarker+"\ndtoverlay=max98357a,sdmode-pin=16\ndtoverlay=i2s-mmap\n"+mupihatAudioEndMarker+"\ndtparam=spi=on\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := setMuPiHATAudioBlock(path, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "dtparam=i2c_arm=on\ndtparam=spi=on\n" {
		t.Fatalf("expected only the managed block removed, surrounding lines kept in order: %q", raw)
	}
}

// Scenario 1: a completely empty config.txt gets the full CORE block.
func TestSetMuPiHATCoreBlockOnEmptyFileWritesFullBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	changed, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected the first enable to change the file: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, mupihat.CoreConfigBeginMarker) || !strings.Contains(content, mupihat.CoreConfigEndMarker) {
		t.Fatalf("expected the managed block markers to be present: %s", content)
	}
	for _, line := range mupihat.CoreConfigLines {
		if !strings.Contains(content, line) {
			t.Errorf("expected %q in the written file: %s", line, content)
		}
	}
	for _, s := range statuses {
		if s.Status != bootconfig.StatusManaged {
			t.Errorf("expected %q to be managed, got %q", s.Expected, s.Status)
		}
	}
}

// Scenario 2: a second enable call is a true no-op, never duplicating.
func TestSetMuPiHATCoreBlockSecondEnableIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setMuPiHATCoreBlock(path, true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed, _, err := setMuPiHATCoreBlock(path, true)
	if err != nil || changed {
		t.Fatalf("expected the second enable to be a no-op: changed=%v err=%v", changed, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("expected the file to be byte-identical after the no-op enable:\nbefore=%q\nafter=%q", before, after)
	}
	for _, line := range mupihat.CoreConfigLines {
		if strings.Count(string(after), line) != 1 {
			t.Errorf("expected %q to appear exactly once, got %d: %s", line, strings.Count(string(after), line), after)
		}
	}
}

// Scenario 3/9: an externally-set dtparam=i2c_arm=on (e.g. from
// dietpi-config) must never be duplicated into our block.
func TestSetMuPiHATCoreBlockNeverDuplicatesAnExternalExactMatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=i2c_arm=on\n"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected the enable to still change the file (other lines are missing): changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Count(content, "dtparam=i2c_arm=on") != 1 {
		t.Fatalf("expected exactly one dtparam=i2c_arm=on line, got %d: %s", strings.Count(content, "dtparam=i2c_arm=on"), content)
	}
	for _, s := range statuses {
		if s.Expected == "dtparam=i2c_arm=on" && s.Status != bootconfig.StatusSatisfiedExternal {
			t.Fatalf("expected dtparam=i2c_arm=on to be satisfied_external, got %#v", s)
		}
	}
}

// Scenario 4: an externally-set correct baudrate is satisfied, not
// managed, and not duplicated.
func TestSetMuPiHATCoreBlockExternalCorrectBaudrateIsSatisfied(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=i2c_arm_baudrate=50000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "dtparam=i2c_arm_baudrate=50000") != 1 {
		t.Fatalf("expected no duplication: %s", raw)
	}
	for _, s := range statuses {
		if s.Expected == "dtparam=i2c_arm_baudrate=50000" && s.Status != bootconfig.StatusSatisfiedExternal {
			t.Fatalf("expected satisfied_external, got %#v", s)
		}
	}
}

// Scenario 5: a conflicting external baudrate must never be
// double-written, and must be reported back as a conflict.
func TestSetMuPiHATCoreBlockConflictingBaudrateIsNeverDuplicated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=i2c_arm_baudrate=100000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "dtparam=i2c_arm_baudrate=100000") {
		t.Fatalf("expected the original external baudrate untouched: %s", content)
	}
	if strings.Contains(content, "dtparam=i2c_arm_baudrate=50000") {
		t.Fatalf("expected no second, conflicting baudrate line ever written: %s", content)
	}
	found := false
	for _, s := range statuses {
		if s.Expected != "dtparam=i2c_arm_baudrate=50000" {
			continue
		}
		found = true
		if s.Status != bootconfig.StatusConflict || s.Actual != "dtparam=i2c_arm_baudrate=100000" {
			t.Fatalf("expected a reported conflict against the external value, got %#v", s)
		}
	}
	if !found {
		t.Fatal("expected a status entry for the baudrate line")
	}
	if bootconfig.Configured(statuses) {
		t.Fatal("a conflict must never report the block as fully configured")
	}
}

// Scenario 6: an already-correct external gpio-poweroff is never
// duplicated.
func TestSetMuPiHATCoreBlockExternalCorrectGPIOPoweroffIsNeverDuplicated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtoverlay=gpio-poweroff,gpiopin=4,active_low=1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, _, err := setMuPiHATCoreBlock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "dtoverlay=gpio-poweroff") != 1 {
		t.Fatalf("expected no duplication of gpio-poweroff: %s", raw)
	}
}

// Scenario 7: a diverging external gpio-poweroff is a conflict, never
// silently overwritten or duplicated.
func TestSetMuPiHATCoreBlockDivergingGPIOPoweroffIsAConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtoverlay=gpio-poweroff,gpiopin=26,active_low=0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "dtoverlay=gpio-poweroff,gpiopin=26,active_low=0") {
		t.Fatalf("expected the original external overlay untouched: %s", content)
	}
	if strings.Contains(content, "gpiopin=4") {
		t.Fatalf("expected no conflicting second gpio-poweroff overlay ever written: %s", content)
	}
	for _, s := range statuses {
		if s.Key == "dtoverlay:gpio-poweroff" && s.Status != bootconfig.StatusConflict {
			t.Fatalf("expected a reported conflict, got %#v", s)
		}
	}
}

// Scenario 8: an already-correct external gpio-shutdown is never
// duplicated.
func TestSetMuPiHATCoreBlockExternalCorrectGPIOShutdownIsNeverDuplicated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, _, err := setMuPiHATCoreBlock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "dtoverlay=gpio-shutdown") != 1 {
		t.Fatalf("expected no duplication of gpio-shutdown: %s", raw)
	}
}

// Scenario 9: a partially-complete manufacturer configuration only gets
// the genuinely missing lines added, nothing else touched.
func TestSetMuPiHATCoreBlockPartialConfigurationOnlyAddsMissingLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "dtparam=i2c_arm=on\ndtparam=i2c1=on\ndtparam=spi=on\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	changed, statuses, err := setMuPiHATCoreBlock(path, true)
	if err != nil || !changed {
		t.Fatalf("expected a change for the missing lines: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Count(content, "dtparam=i2c_arm=on") != 1 || strings.Count(content, "dtparam=i2c1=on") != 1 {
		t.Fatalf("expected the already-present lines to stay exactly once, not be duplicated into our block: %s", content)
	}
	if !strings.Contains(content, "dtparam=spi=on") {
		t.Fatalf("expected the unrelated foreign line to survive untouched: %s", content)
	}
	if !strings.Contains(content, "dtparam=i2c_arm_baudrate=50000") || !strings.Contains(content, "dtoverlay=gpio-poweroff") || !strings.Contains(content, "dtoverlay=gpio-shutdown") {
		t.Fatalf("expected the genuinely missing lines to be added: %s", content)
	}
	for _, s := range statuses {
		switch s.Expected {
		case "dtparam=i2c_arm=on", "dtparam=i2c1=on":
			if s.Status != bootconfig.StatusSatisfiedExternal {
				t.Errorf("expected %q satisfied_external, got %q", s.Expected, s.Status)
			}
		default:
			if s.Status != bootconfig.StatusManaged {
				t.Errorf("expected %q managed, got %q", s.Expected, s.Status)
			}
		}
	}
}

// Scenario: disabling removes exactly our managed block, leaving any
// externally-satisfied/conflicting lines (which were never ours to
// remove) untouched.
func TestSetMuPiHATCoreBlockDisableRemovesOnlyOurManagedBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=i2c_arm=on\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setMuPiHATCoreBlock(path, true); err != nil {
		t.Fatal(err)
	}
	changed, _, err := setMuPiHATCoreBlock(path, false)
	if err != nil || !changed {
		t.Fatalf("expected disabling to change the file: changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Contains(content, mupihat.CoreConfigBeginMarker) {
		t.Fatalf("expected our managed block to be gone: %s", content)
	}
	if !strings.Contains(content, "dtparam=i2c_arm=on") {
		t.Fatalf("expected the external, never-ours line to survive disabling: %s", content)
	}
}

// Scenario 10: AUDIO and CORE are independently managed blocks -- toggling
// one must never touch the other.
func TestMuPiHATAudioAndCoreBlocksAreIndependent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := setMuPiHATAudioBlock(path, true); err != nil {
		t.Fatal(err)
	}
	afterAudio, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterAudio), mupihat.CoreConfigBeginMarker) {
		t.Fatalf("enabling AUDIO must never write the CORE block: %s", afterAudio)
	}
	if _, _, err := setMuPiHATCoreBlock(path, true); err != nil {
		t.Fatal(err)
	}
	afterCore, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterCore), mupihatAudioBeginMarker) || !strings.Contains(string(afterCore), "dtoverlay=max98357a,sdmode-pin=16") {
		t.Fatalf("enabling CORE must leave the existing AUDIO block untouched: %s", afterCore)
	}
	if _, err := setMuPiHATAudioBlock(path, false); err != nil {
		t.Fatal(err)
	}
	afterAudioDisable, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(afterAudioDisable)
	if strings.Contains(content, mupihatAudioBeginMarker) {
		t.Fatalf("disabling AUDIO must remove only the AUDIO block: %s", content)
	}
	if !strings.Contains(content, mupihat.CoreConfigBeginMarker) || !strings.Contains(content, "dtoverlay=gpio-shutdown") {
		t.Fatalf("disabling AUDIO must leave the CORE block fully intact: %s", content)
	}
}

func TestSambaConfig(t *testing.T) {
	guest, err := sambaConfig("guest", "MuPiBox", "WORKGROUP")
	if err != nil || !strings.Contains(guest, "path = /srv/mupibox") || !strings.Contains(guest, "guest ok = yes") {
		t.Fatalf("unexpected guest config: %q %v", guest, err)
	}
	protected, err := sambaConfig("password", "Music", "HOME")
	if err != nil || !strings.Contains(protected, "valid users = mupibox") || strings.Contains(protected, "guest ok = yes") {
		t.Fatalf("unexpected password config: %q %v", protected, err)
	}
	if _, err = sambaConfig("guest", "bad/name", "HOME"); err == nil {
		t.Fatal("accepted invalid share name")
	}
}

func TestValidateNASRequestRejectsUnsafeFields(t *testing.T) {
	valid := request{NASID: "home-nas", NASServer: "192.168.249.20", NASShare: "Music", NASUsername: "mupi", NASPassword: "secret"}
	if err := validateNASRequest(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := []request{
		{NASID: "../bad", NASServer: "nas", NASShare: "Music", NASUsername: "u"},
		{NASID: "nas", NASServer: "nas/share", NASShare: "Music", NASUsername: "u"},
		{NASID: "nas", NASServer: "nas", NASShare: "../Music", NASUsername: "u"},
		{NASID: "nas", NASServer: "nas", NASShare: "Music", NASUsername: "bad\nuser"},
	}
	for _, input := range cases {
		if err := validateNASRequest(input); err == nil {
			t.Fatalf("unsafe request accepted: %#v", input)
		}
	}
}

func TestNASTargetPathOutsideSambaShare(t *testing.T) {
	path, err := nasTargetPath("family-nas")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/var/lib/mupibox-ng/mounts/nas/family-nas" {
		t.Fatalf("path=%q", path)
	}
	legacy, err := legacyNASTargetPath("family-nas")
	if err != nil {
		t.Fatal(err)
	}
	if legacy != "/srv/mupibox/nas/family-nas" {
		t.Fatalf("legacy=%q", legacy)
	}
}

// The OnOff SHIM gets its own block with the two power overlays, is not
// written over a MuPiHAT that already provides them, and a MuPiHAT
// enabled later replaces it.
func TestSetOnOffShimBlockAndMuPiHATTakeover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=audio=on\n"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, statuses, err := setOnOffShimBlock(path, true)
	if err != nil || !changed || !bootconfig.Configured(statuses) {
		t.Fatalf("enable: changed=%v err=%v statuses=%+v", changed, err, statuses)
	}
	raw, _ := os.ReadFile(path)
	want := "dtparam=audio=on\n" + onoffshim.ConfigBeginMarker + "\n" + strings.Join(onoffshim.ConfigLines, "\n") + "\n" + onoffshim.ConfigEndMarker + "\n"
	if string(raw) != want {
		t.Fatalf("written:\n%s\nwant:\n%s", raw, want)
	}

	if _, _, err := setMuPiHATCoreBlock(path, true); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), onoffshim.ConfigBeginMarker) {
		t.Fatalf("the MuPiHAT core must replace the SHIM block: %s", raw)
	}
	for _, line := range onoffshim.ConfigLines {
		if strings.Count(string(raw), line) != 1 {
			t.Fatalf("%q must appear once, in the MuPiHAT block: %s", line, raw)
		}
	}

	// With the MuPiHAT core present the SHIM has nothing to add.
	changed, statuses, err = setOnOffShimBlock(path, true)
	if err != nil || changed || !bootconfig.Configured(statuses) {
		t.Fatalf("SHIM over MuPiHAT: changed=%v err=%v statuses=%+v", changed, err, statuses)
	}

	if _, _, err := setMuPiHATCoreBlock(path, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setOnOffShimBlock(path, false); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != "dtparam=audio=on\n" {
		t.Fatalf("disabling both must restore the file: %q", raw)
	}
}
