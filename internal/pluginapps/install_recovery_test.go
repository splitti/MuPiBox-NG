package pluginapps

import (
	"os"
	"path/filepath"
	"testing"
)

func versioned(t *testing.T, version string) []byte {
	t.Helper()
	manifest := validSample()
	manifest.Version = version
	return sampleArchive(t, manifest, map[string]string{"js/deep.js": version})
}

// Every state an interrupted update or removal can leave behind.
func TestRecoverAfterPowerCut(t *testing.T) {
	const id = "community.tictactoe"
	approved := validSample().Permissions
	for name, c := range map[string]struct {
		cut  func(t *testing.T, apps string)
		want string // installed version afterwards, "" for none
	}{
		"while unpacking": {func(t *testing.T, apps string) {
			must(t, os.MkdirAll(filepath.Join(apps, ".install-1", "js"), 0o700))
		}, "0.1.0"},
		"between the renames": {func(t *testing.T, apps string) {
			must(t, os.Rename(filepath.Join(apps, id), filepath.Join(apps, id+".previous")))
		}, "0.1.0"},
		"new version without manifest": {func(t *testing.T, apps string) {
			must(t, os.Rename(filepath.Join(apps, id), filepath.Join(apps, id+".previous")))
			must(t, os.MkdirAll(filepath.Join(apps, id), 0o700))
		}, "0.1.0"},
		"old version half deleted": {func(t *testing.T, apps string) {
			must(t, os.MkdirAll(filepath.Join(apps, id+".previous", "js"), 0o700))
		}, "0.1.0"},
		"removal half done": {func(t *testing.T, apps string) {
			must(t, os.MkdirAll(filepath.Join(apps, ".remove-1"), 0o700))
			must(t, os.Rename(filepath.Join(apps, id), filepath.Join(apps, ".remove-1", id)))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := &Manager{Root: t.TempDir()}
			if _, err := m.Install(versioned(t, "0.1.0"), approved); err != nil {
				t.Fatal(err)
			}
			must(t, m.SetEnabled(id, false))
			c.cut(t, m.appsDir())
			after := &Manager{Root: m.Root}
			after.Recover()
			app, err := after.Lookup(id)
			if c.want == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("removed app is back: %+v %v", app, err)
				}
			} else if err != nil || app.Version != c.want || app.Enabled {
				t.Fatalf("got %+v, %v; want blocked %s", app, err, c.want)
			}
			entries, _ := os.ReadDir(m.appsDir())
			for _, entry := range entries {
				if entry.Name() != id {
					t.Errorf("leftover %s", entry.Name())
				}
			}
			// The next update works and keeps the parents' block.
			app, err = after.Install(versioned(t, "0.2.0"), approved)
			if err != nil || app.Version != "0.2.0" || app.Enabled != (c.want == "") {
				t.Fatalf("update after recovery: %+v %v", app, err)
			}
		})
	}
}

func TestInstallItselfRecoversFirst(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	approved := validSample().Permissions
	if _, err := m.Install(versioned(t, "0.1.0"), approved); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(m.appsDir(), "community.tictactoe")
	must(t, m.SetEnabled("community.tictactoe", false))
	must(t, os.Rename(target, target+previousSuffix))
	app, err := m.Install(versioned(t, "0.2.0"), approved)
	if err != nil || app.Enabled {
		t.Fatalf("a blocked app came back enabled: %+v %v", app, err)
	}
}

func TestRemoveLeavesNothingToRestore(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(versioned(t, "0.1.0"), validSample().Permissions); err != nil {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Join(m.appsDir(), "community.tictactoe.previous"), 0o700))
	must(t, m.Remove("community.tictactoe"))
	m.Recover()
	if entries, _ := os.ReadDir(m.appsDir()); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

// Power cut after the renames, before the old version is deleted.
func TestRecoverKeepsTheBlockOfACompleteUpdate(t *testing.T) {
	const id = "community.tictactoe"
	approved := validSample().Permissions
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(versioned(t, "0.1.0"), approved); err != nil {
		t.Fatal(err)
	}
	must(t, m.SetEnabled(id, false))
	target := filepath.Join(m.appsDir(), id)
	kept := filepath.Join(m.Root, "old")
	must(t, os.CopyFS(kept, os.DirFS(target)))
	if _, err := m.Install(versioned(t, "0.2.0"), approved); err != nil {
		t.Fatal(err)
	}
	must(t, os.Rename(kept, target+previousSuffix))
	m.Recover()
	app, err := m.Lookup(id)
	if err != nil || app.Version != "0.2.0" || app.Enabled {
		t.Fatalf("got %+v, %v; want blocked 0.2.0", app, err)
	}
	if _, err := os.Lstat(target + previousSuffix); !os.IsNotExist(err) {
		t.Fatal("old version left behind")
	}
}

func TestReservedAppID(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	manifest := validSample()
	manifest.ID += previousSuffix
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err == nil {
		t.Fatal("reserved ID accepted")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
