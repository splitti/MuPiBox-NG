package pluginapps

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutostartSelectionLifecycle(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	one := validSample()
	two := one
	two.ID = "community.second"
	two.Name = "Second"
	for _, app := range []Manifest{one, two} {
		if _, err := m.Install(sampleArchive(t, app, nil), app.Permissions); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(want string) {
		t.Helper()
		got, err := (&Manager{Root: m.Root}).Autostart()
		if err != nil || got != want {
			t.Fatalf("autostart = %q, %v; want %q", got, err, want)
		}
	}
	assert("")
	if err := m.SetAutostart(one.ID); err != nil {
		t.Fatal(err)
	}
	assert(one.ID)
	if err := m.SetAutostart(two.ID); err != nil {
		t.Fatal(err)
	}
	assert(two.ID)
	for _, id := range []string{"../bad", "community.not-installed"} {
		if err := m.SetAutostart(id); err == nil {
			t.Fatal("invalid id accepted")
		}
		assert(two.ID)
	}
	if err := m.SetEnabled(one.ID, false); err != nil {
		t.Fatal(err)
	}
	assert(two.ID)
	if err := m.SetAutostart(one.ID); err == nil {
		t.Fatal("disabled app accepted")
	}
	if err := m.SetEnabled(two.ID, false); err != nil {
		t.Fatal(err)
	}
	assert("")
	if err := m.SetEnabled(two.ID, true); err != nil {
		t.Fatal(err)
	}
	assert("")
	if err := m.SetAutostart(two.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(two.ID); err != nil {
		t.Fatal(err)
	}
	assert("")
	if err := m.SetEnabled(one.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.SetAutostart(one.ID); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(m.Root, "autostart"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe setting mode", err)
	}
	one.Version = "0.1.1"
	if _, err := m.Install(sampleArchive(t, one, nil), one.Permissions); err != nil {
		t.Fatal(err)
	}
	assert(one.ID)
	if err := m.SetAutostart(""); err != nil {
		t.Fatal(err)
	}
	assert("")
}
