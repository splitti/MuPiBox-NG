package updater

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPruneUpdateBackupsKeepsNewestAndNeverTouchesOtherFiles(t *testing.T) {
	layout := Layout{Root: t.TempDir()}
	if err := layout.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, name := range []string{
		"pre-update-20261101-100000", "pre-update-20261102-100000", "pre-update-20261103-100000",
		"pre-update-20261104-100000", "pre-update-20261105-100000",
		"pre-tidal-20261123-095657", "pre-update-manual",
	} {
		if err := os.MkdirAll(filepath.Join(root, name, "spotify"), 0750); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"pre-update-20261020-000000.db", "manual-pre-alpha71.db"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("db"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(root, "pre-update-20261001-000000")); err != nil {
		t.Fatal(err)
	}

	// An open update cycle blocks every prune, including of its own backup.
	if err := layout.CreatePendingMarker("1.0.0", "0.2.0-alpha.96", filepath.Join(root, "pre-update-20261101-100000")); err != nil {
		t.Fatal(err)
	}
	if removed := layout.PruneUpdateBackups(root, 3); removed != nil {
		t.Fatalf("pruned while an update was pending: %v", removed)
	}
	if err := layout.DeletePendingMarker(); err != nil {
		t.Fatal(err)
	}

	removed := layout.PruneUpdateBackups(root, 3)
	if want := []string{"pre-update-20261101-100000", "pre-update-20261102-100000"}; !reflect.DeepEqual(removed, want) {
		t.Fatalf("removed = %v, want %v", removed, want)
	}
	for _, kept := range []string{
		"pre-update-20261103-100000", "pre-update-20261104-100000", "pre-update-20261105-100000",
		"pre-tidal-20261123-095657", "pre-update-manual", "pre-update-20261020-000000.db",
		"manual-pre-alpha71.db", "pre-update-20261001-000000",
	} {
		if _, err := os.Lstat(filepath.Join(root, kept)); err != nil {
			t.Fatalf("%s must be kept: %v", kept, err)
		}
	}
	if _, err := os.Stat(elsewhere); err != nil {
		t.Fatalf("symlink target touched: %v", err)
	}
	if removed := layout.PruneUpdateBackups(root, 3); removed != nil {
		t.Fatalf("second prune removed %v", removed)
	}
}
