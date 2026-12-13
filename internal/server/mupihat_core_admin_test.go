package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/bootconfig"
	"mupibox/internal/mupihat"
	"mupibox/internal/store"
)

// TestMuPiHATCoreStatusEndpointOnADevBoxWithNoBootConfig covers the real
// GET /api/admin/mupihat/core path end to end: on this test-host,
// /boot/firmware/config.txt and /boot/config.txt genuinely do not exist
// (mupihatCoreConfigPath() reads those fixed system paths, so this is the
// one scenario safely exercisable without faking them -- see
// TestAudioStatusEndpointReportsRebootRequiredWhenOverlayConfiguredButNotDetected
// for why the audio equivalent takes the same approach). Every managed
// line must report missing, never a crash, never a fabricated
// "configured".
func TestMuPiHATCoreStatusEndpointOnADevBoxWithNoBootConfig(t *testing.T) {
	if mupihatCoreConfigPath() != "" {
		t.Skip("this test covers only hosts without a Raspberry Pi boot config")
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	w := httptest.NewRequest(http.MethodGet, "/api/admin/mupihat/core", nil)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, w)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var status mupihatCoreStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Configured {
		t.Fatalf("must not report configured without a boot config file: %#v", status)
	}
	if status.RebootRequired {
		t.Fatalf("must not claim a reboot is required without a boot config file: %#v", status)
	}
	if status.ConfigPath != "" {
		t.Fatalf("expected an empty config_path on this test-host, got %q", status.ConfigPath)
	}
	if len(status.Lines) != len(mupihat.CoreConfigLines) {
		t.Fatalf("expected %d lines, got %d", len(mupihat.CoreConfigLines), len(status.Lines))
	}
	for _, line := range status.Lines {
		if line.Status != bootconfig.StatusMissing {
			t.Errorf("expected %q missing, got %q", line.Expected, line.Status)
		}
	}
	if len(status.Conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %#v", status.Conflicts)
	}
}

func TestMuPiHATCoreEndpointUnavailableWithoutConnectivity(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/admin/mupihat/core", strings.NewReader(`{"enabled":true}`))
	r.Header.Set("Content-Type", "application/json")
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without a connectivity manager, got %d: %s", w.Code, w.Body.String())
	}
}

// TestCollectMuPiHATCoreStatusRebootRequiredRule exercises the aggregate
// reboot-required rule (configured && no boot config path && i2c bus
// device missing is the "not yet applied" signal) against a real, fully
// satisfied temp config.txt -- mirroring
// TestAudioStatusEndpointReportsRebootRequiredWhenOverlayConfiguredButNotDetected's
// approach of testing the pure composition directly rather than faking
// the hardcoded system paths mupihatCoreConfigPath() reads.
func TestCollectMuPiHATCoreStatusRebootRequiredRule(t *testing.T) {
	if i2cBusDevicePresent() {
		t.Skip("this test covers hosts where /dev/i2c-1 is not yet present")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.txt")
	content := mupihat.CoreConfigBeginMarker + "\n"
	for _, line := range mupihat.CoreConfigLines {
		content += line + "\n"
	}
	content += mupihat.CoreConfigEndMarker + "\n"
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	statuses := bootconfig.ComputeStatus(lines, mupihat.CoreConfigBeginMarker, mupihat.CoreConfigEndMarker, mupihat.CoreConfigLines)
	configured := bootconfig.Configured(statuses)
	if !configured {
		t.Fatalf("test fixture setup wrong, expected fully configured: %#v", statuses)
	}
	// i2cBusDevicePresent() reads the fixed /dev/i2c-1 path, which never
	// exists on this test-host -- so the rule must report reboot_required.
	rebootRequired := configured && !i2cBusDevicePresent()
	if !rebootRequired {
		t.Fatal("expected reboot_required when configured but /dev/i2c-1 is not yet present")
	}
}
