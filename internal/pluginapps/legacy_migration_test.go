package pluginapps

import "testing"

func TestLegacyMigrationSignedLostNotesSeedRequiresNativeConsent(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	if err := m.InstallLegacySeed(NotesID); err != nil {
		t.Fatal(err)
	}
	app, err := m.Lookup(NotesID)
	if err != nil || !app.Enabled || app.Runtime != NotesRuntime {
		t.Fatalf("signed seed failed: %+v %v", app, err)
	}
	if m.QtRuntimeApproved(NotesID) {
		t.Fatal("migration bypassed native Qt consent")
	}
	if err = m.SetEnabled(NotesID, false); err != nil {
		t.Fatal(err)
	}
	if err = m.InstallLegacySeed(NotesID); err != nil {
		t.Fatal(err)
	}
	app, _ = m.Lookup(NotesID)
	if app.Enabled {
		t.Fatal("existing disabled app was reenabled")
	}
}
