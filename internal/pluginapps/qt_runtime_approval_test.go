package pluginapps

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func installStagedQtFixture(t *testing.T, m *Manager, id string) string {
	t.Helper()
	app := validSample()
	app.ID = id
	app.Name = "Test Native Notes"
	app.Runtime = "qtquick"
	app.Category = "games"
	app.Permissions = []string{"audio", "controller", "storage"}
	app.Entry = "MupiNotesCommunity.qml"
	app.Version = "0.1.0-alpha.4"
	dir := filepath.Join(m.appsDir(), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(app)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".signed-notes"), []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "manifest.json")
}

func TestQtRuntimeApprovalDefaultDenyVersionBoundRevocable(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	name := installStagedQtFixture(t, m, "official.mupi-lost-notes")
	if m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("native Qt cannot start without owner approval")
	}
	if err := m.QtRuntimeConsentSet(true); err != nil {
		t.Fatal(err)
	}
	if !m.QtRuntimeConsentGet() {
		t.Fatal("missing global approval")
	}

	if _, err := m.QtRuntimeApprovalSet(NotesID, true, "0.1.0-alpha.3"); !errors.Is(err, ErrQtApprovalVersionChanged) {
		t.Fatalf("stale confirmation must be rejected, got %v", err)
	}
	if m.QtRuntimeApproved(NotesID) {
		t.Fatal("stale confirmation approved a newer version")
	}
	granted, err := m.QtRuntimeApprovalSet(NotesID, true, "0.1.0-alpha.4")
	if err != nil || !granted.Approved || !m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatalf("approve: %v %#v", err, granted)
	}
	// A same-version repackage must NOT inherit runtime approval.
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var app Manifest
	if err = json.Unmarshal(raw, &app); err != nil {
		t.Fatal(err)
	}
	app.Name = "Changed game"
	raw, _ = json.Marshal(app)
	if err = os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("changed manifest silently inherited approval")
	}
	if _, err = m.QtRuntimeApprovalSet("official.mupi-lost-notes", true, ""); err != nil {
		t.Fatal(err)
	}
	if !m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("cannot approve changed version")
	}
	if _, err = m.QtRuntimeApprovalSet("official.mupi-lost-notes", false, ""); err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("revocation ignored")
	}
	if _, err := m.QtRuntimeApprovalSet("official.mupi-lost-notes", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.QtRuntimeConsentSet(false); err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("global runtime consent revoked but executable app still approved")
	}
	if err := m.QtRuntimeConsentSet(true); err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApproved("official.mupi-lost-notes") {
		t.Fatal("old app approvals resurrected after re-enabling global consent")
	}

	if _, err = m.QtRuntimeApprovalSet("../../root", true, ""); err == nil {
		t.Fatal("traversal accepted")
	}
	if _, err = m.QtRuntimeApprovalSet(NotesID, true, "0.1.0-alpha.4"); err != nil {
		t.Fatal(err)
	}
	if err = m.SetEnabled(NotesID, false); err != nil {
		t.Fatal(err)
	}
	disabled, err := m.Lookup(NotesID)
	if err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApproved(NotesID) || !m.QtRuntimeApprovalCurrent(disabled) {
		t.Fatal("disabled app should show its stored approval in Admin but cannot launch")
	}
	if _, err = m.QtRuntimeApprovalSet(NotesID, false, disabled.Version); err != nil {
		t.Fatal(err)
	}
	if m.QtRuntimeApprovalCurrent(disabled) {
		t.Fatal("revocation for a disabled app was ignored")
	}
}

func TestQtRuntimeApprovalCannotEnableGeneralUntrustedExecutablePackages(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	installStagedQtFixture(t, m, "community.unreviewed-qml")
	if _, err := m.Lookup("community.unreviewed-qml"); err == nil {
		t.Fatal("untrusted QML allowed by lookup")
	}
	if _, err := m.QtRuntimeApprovalSet("community.unreviewed-qml", true, ""); err == nil {
		t.Fatal("owner policy allowed unrelated QML")
	}
	if m.QtRuntimeApproved("community.unreviewed-qml") {
		t.Fatal("untrusted QML runtime approved")
	}
}
