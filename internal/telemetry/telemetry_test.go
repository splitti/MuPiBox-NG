package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDisabledByDefaultAndPersistentOptIn(t *testing.T) {
	s := New(t.TempDir())
	state, err := s.Status()
	if err != nil || state.Enabled {
		t.Fatalf("default must be off: %#v, %v", state, err)
	}
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	state, err = s.Status()
	if err != nil || !state.Enabled {
		t.Fatalf("enabled state not saved: %#v %v", state, err)
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "serial") {
		t.Fatal("serial must never be persisted")
	}
	if st, err := os.Stat(s.path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("unexpected consent file permissions: %v %v", st, err)
	}
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	state, err = s.Status()
	if err != nil || state.Enabled || !state.PendingDeletion {
		t.Fatalf("opt-out must queue erasure: %#v %v", state, err)
	}
}

func TestInvalidConsentVersionFailsClosed(t *testing.T) {
	s := New(t.TempDir())
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.path), "telemetry-consent.json"), []byte(`{"enabled":true,"consent_version":"legacy","token":"value"}`), 0600); err != nil {
		t.Fatal(err)
	}
	state, err := s.Status()
	if err != nil || state.Enabled {
		t.Fatalf("old consent cannot opt in: %#v %v", state, err)
	}
}

func TestNoNetworkWhenDisabled(t *testing.T) {
	s := New(t.TempDir())
	s.reportURL = "http://127.0.0.1:1/"
	s.eraseURL = "http://127.0.0.1:1/"
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s.process(ctx, "alpha.25")
	state, err := s.Status()
	if err != nil || state.LastError != "" || state.Enabled {
		t.Fatalf("disabled service should do nothing: %#v %v", state, err)
	}
}

func TestParseRelease(t *testing.T) {
	if got := parseRelease("NAME=Debian\nID=debian\nVERSION_ID=13\n"); got != "debian" {
		t.Fatalf("got %s", got)
	}
	if got := parseRelease("ID=\"raspbian\""); got != "raspbian" {
		t.Fatalf("got %s", got)
	}
	if got := parseRelease("ID=\"bad name\""); got != "unknown" {
		t.Fatalf("got %s", got)
	}
}

func TestRepeatedOptOutQueuesAllPendingErases(t *testing.T) {
	s := New(t.TempDir())
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	p, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.PendingDeleteTokens) != 2 || p.PendingDeleteTokens[0] == p.PendingDeleteTokens[1] {
		t.Fatalf("must keep both pending tokens: %#v", p)
	}
}

// A reminder is local-only and never constitutes consent or a telemetry report.
// The calendar-month marker is persisted so another browser does not prompt twice.
func TestMonthlyReminderLocalAndOptInAware(t *testing.T) {
	s := New(t.TempDir())
	st, err := s.MarkReminderShown()
	if err != nil {
		t.Fatal(err)
	}
	want := time.Now().UTC().Format("2006-01")
	if st.LastReminderMonth != want || st.Enabled || st.LastReport != "" {
		t.Fatalf("unexpected reminder status: %#v", st)
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "\"token\":") {
		t.Fatal("reminder must not create tracking token")
	}
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	newState, err := s.MarkReminderShown()
	if err != nil {
		t.Fatal(err)
	}
	if !newState.Enabled || newState.LastReminderMonth != want {
		t.Fatalf("enabled statistics must not alter reminder month: %#v", newState)
	}
}

// Popup preferences do not grant consent for any statistic transmission.
func TestIndependentPopupPreferencesPersist(t *testing.T) {
	s := New(t.TempDir())
	initial, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !initial.DonationPopupEnabled || !initial.StatisticsPopupEnabled {
		t.Fatalf("both reminders should default on: %+v", initial)
	}
	if err := s.SetPopupPreferences(false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkDonationShown(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkReminderShown(); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.DonationPopupEnabled || st.StatisticsPopupEnabled || st.LastDonationMonth != "" || st.LastReminderMonth != "" {
		t.Fatalf("disabled reminders should remain disabled: %+v", st)
	}
	if st.Enabled {
		t.Fatal("disabling reminders must not opt in")
	}
	if err := s.SetPopupPreferences(true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkDonationShown(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkReminderShown(); err != nil {
		t.Fatal(err)
	}
	st, err = s.Status()
	if err != nil {
		t.Fatal(err)
	}
	want := time.Now().UTC().Format("2006-01")
	if !st.DonationPopupEnabled || !st.StatisticsPopupEnabled || st.LastDonationMonth != want || st.LastReminderMonth != want {
		t.Fatalf("month not stored on box: %+v", st)
	}
	newService := New(filepath.Dir(s.path))
	fromDisk, err := newService.Status()
	if err != nil || !fromDisk.DonationPopupEnabled || fromDisk.LastDonationMonth != want {
		t.Fatalf("month was not persisted: %+v / %v", fromDisk, err)
	}
}
