package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func sampleArchive(t *testing.T, manifest Manifest, extras map[string]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	z := zip.NewWriter(buf)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"manifest.json": string(raw), "index.html": "<!doctype html><title>test</title>", "app.js": "console.log('ok');"}
	for k, v := range extras {
		files[k] = v
	}
	for name, content := range files {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func validSample() Manifest {
	return Manifest{APIVersion: "1", ID: "community.tictactoe", Name: "Tic Tac Toe", Version: "0.1.0", Runtime: "web", Entry: "index.html", Permissions: []string{"storage", "controller"}}
}
func TestPluginLifecycle(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	pkg := sampleArchive(t, validSample(), nil)
	if _, err := m.Install(pkg, []string{"storage"}); err == nil {
		t.Fatal("permission approval not enforced")
	}
	app, err := m.Install(pkg, []string{"storage", "controller"})
	if err != nil {
		t.Fatal(err)
	}
	if app.ID != "community.tictactoe" {
		t.Fatal(app)
	}
	found, err := m.List()
	if err != nil || len(found) != 1 {
		t.Fatalf("list: %v %v", found, err)
	}
	entry, err := m.File(app.ID, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatal(err)
	}
	if _, err := m.File(app.ID, "../manifest.json"); err == nil {
		t.Fatal("path traversal allowed")
	}
	if err := m.StorageSet(app.ID, "wins", json.RawMessage("5")); err != nil {
		t.Fatal(err)
	}
	saved, err := m.StorageGet(app.ID, "wins")
	if err != nil || string(saved) != "5" {
		t.Fatalf("get %s: %v", saved, err)
	}
	if err := m.StorageSet(app.ID, "../../oops", json.RawMessage("5")); err == nil {
		t.Fatal("invalid key accepted")
	}
	if err := m.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	if state, err := m.Lookup(app.ID); err != nil || state.Enabled {
		t.Fatalf("disable: %v %v", state, err)
	}
	if _, err := m.File(app.ID, "index.html"); err == nil {
		t.Fatal("disabled app still serves asset")
	}
	updated := validSample()
	updated.Version = "0.2.0"
	if _, err := m.Install(sampleArchive(t, updated, nil), updated.Permissions); err != nil {
		t.Fatal(err)
	}
	if state, err := m.Lookup(app.ID); err != nil || state.Enabled {
		t.Fatalf("update re-enabled disabled app: %v %v", state, err)
	}
	if err := m.SetEnabled(app.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.File(app.ID, "index.html"); err != nil {
		t.Fatal("re-enable failed", err)
	}
	if v, err := m.StorageGet(app.ID, "wins"); err != nil || string(v) != "5" {
		t.Fatalf("state lost on update %s: %v", v, err)
	}
	if err := m.Remove(app.ID); err != nil {
		t.Fatal(err)
	}
	if a, err := m.List(); err != nil || len(a) != 0 {
		t.Fatalf("remove: %v %v", a, err)
	}
	if _, err := os.Stat(filepath.Join(m.Root, "data", app.ID, "wins.json")); err != nil {
		t.Fatal("stored data should survive uninstall for possible reinstallation")
	}
}
func TestPluginManifestReject(t *testing.T) {
	for name, modify := range map[string]func(*Manifest){
		"unknown-runtime":       func(a *Manifest) { a.Runtime = "native" },
		"untrusted-qml-runtime": func(a *Manifest) { a.Runtime = "qtquick" },
		"unknown-api":           func(a *Manifest) { a.APIVersion = "2" },
		"unknown-permission":    func(a *Manifest) { a.Permissions = []string{"system"} },
		"network":               func(a *Manifest) { a.Permissions = []string{"network"} },
		"host-network":          func(a *Manifest) { a.NetworkHosts = []string{"example.com"} },
		"html-injection":        func(a *Manifest) { a.Entry = "<img>.html" },
		"path-traversal":        func(a *Manifest) { a.Entry = "../index.html" },
		"invalid-id":            func(a *Manifest) { a.ID = "../../etc" },
		"missing-entry":         func(a *Manifest) { a.Entry = "other.html" },
		"bad-version":           func(a *Manifest) { a.Version = "now" },
	} {
		t.Run(name, func(t *testing.T) {
			a := validSample()
			modify(&a)
			if _, err := Inspect(sampleArchive(t, a, nil)); err == nil {
				t.Fatal("expected manifest rejection")
			}
		})
	}
}
func TestArchiveUnsafePaths(t *testing.T) {
	a := validSample()
	for _, name := range []string{"../root.txt", "/absolute.txt", "x\\bad.js", ".hidden.txt", "foo:bar.js", "../../x.js", "x<script>.js"} {
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			if _, err := Inspect(sampleArchive(t, a, map[string]string{name: "bad"})); err == nil {
				t.Fatal("unsafe archive path accepted")
			}
		})
	}
}
func TestRealGoWasmExamplePackage(t *testing.T) {
	file := "/srv/mupibox/mupibox-ng-plugins/dist/tic-tac-toe.mupiapp"
	if _, err := os.Stat(file); os.IsNotExist(err) {
		t.Skip("reference package not mounted")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "community.tictactoe" {
		t.Fatal(a.ID)
	}
}

// Invalid capability names must be rejected by both preflight and installation
// without modifying a previously installed version or leaving partial files.
func TestUnknownPermissionRejectedBeforeInstallationAndUpdate(t *testing.T) {
	manager := &Manager{Root: t.TempDir()}
	original := validSample()
	original.Permissions = []string{"camera", "photo-save"}
	if _, err := manager.Install(sampleArchive(t, original, nil), original.Permissions); err != nil {
		t.Fatalf("valid photo-save app must install: %v", err)
	}
	invalid := original
	invalid.Version = "0.2.0"
	invalid.Permissions = []string{"camera", "photos"}
	archive := sampleArchive(t, invalid, nil)
	if _, err := Inspect(archive); err == nil || !strings.Contains(err.Error(), `"photos"`) || !strings.Contains(err.Error(), `"photo-save"`) || !strings.Contains(err.Error(), "manifest.json") {
		t.Fatalf("expected actionable manifest permission error; got %v", err)
	}
	if _, err := manager.Install(archive, invalid.Permissions); err == nil || !strings.Contains(err.Error(), "photos") {
		t.Fatalf("unknown permission installation was not rejected: %v", err)
	}
	existing, err := manager.Lookup(original.ID)
	if err != nil || existing.Version != original.Version || !SamePermissions(existing.Permissions, original.Permissions) {
		t.Fatalf("rejected update changed installed app: %+v, %v", existing, err)
	}
	entries, err := os.ReadDir(filepath.Join(manager.Root, "installed"))
	if err != nil || len(entries) != 1 || entries[0].Name() != original.ID {
		t.Fatalf("rejected update left temporary or corrupt files: %+v, %v", entries, err)
	}
}

func TestManifestPermissionSetAndApprovalMustBeExact(t *testing.T) {
	good := validSample()
	good.Permissions = []string{"camera", "photo-save"}
	for _, wrong := range [][]string{{"photos"}, {"camera", "camera"}, {"camera", "photo-save", "audio", "storage", "controller", "photos"}} {
		if err := ValidatePermissions(wrong); err == nil {
			t.Fatalf("unknown/duplicate permissions accepted: %#v", wrong)
		}
	}
	if err := ValidatePermissions(good.Permissions); err != nil {
		t.Fatalf("valid photo permissions rejected: %v", err)
	}
	manager := &Manager{Root: t.TempDir()}
	archive := sampleArchive(t, good, nil)
	for _, approved := range [][]string{{"camera"}, {"camera", "photo-save", "audio"}, {"camera", "photo-save", "photo-save"}} {
		if _, err := manager.Install(archive, approved); err == nil {
			t.Fatalf("mismatched approval accepted: %#v", approved)
		}
	}
	if apps, err := manager.List(); err != nil || len(apps) != 0 {
		t.Fatalf("failed approvals installed an app: %+v, %v", apps, err)
	}
}

// Cover artwork is optional and isolated inside the verified package.
// Native Qt does not guarantee SVG decoding; the cover must be raster.
func TestPluginCoverImageManifestValidation(t *testing.T) {
	valid := validSample()
	valid.Cover = "assets/cover.png"
	archive := sampleArchive(t, valid, map[string]string{"assets/cover.png": "pngdata"})
	inspected, err := Inspect(archive)
	if err != nil || inspected.Cover != valid.Cover {
		t.Fatalf("valid manifest cover rejected: %+v %v", inspected, err)
	}
	for _, wrong := range []string{"../secret.png", "/etc/passwd", "missing.jpg", "assets/cover.svg", "index.html", "assets/script.js"} {
		t.Run(strings.ReplaceAll(wrong, "/", "_"), func(t *testing.T) {
			bad := valid
			bad.Cover = wrong
			if _, err := Inspect(sampleArchive(t, bad, map[string]string{"assets/cover.png": "pngdata"})); err == nil {
				t.Fatalf("unsafe/unsupported cover %q accepted", wrong)
			}
		})
	}
	legacy := validSample()
	if _, err := Inspect(sampleArchive(t, legacy, nil)); err != nil {
		t.Fatalf("legacy manifest with no cover rejected: %v", err)
	}
}

// SMB namespace allowlists are validated before a plugin package is installed.
func TestSharedDirectoryManifestValidation(t *testing.T) {
	valid := validSample()
	valid.Permissions = append(valid.Permissions, "shared-assets")
	valid.SharedDirectories = []string{"books", "accessoires/baerte"}
	assets := map[string]bool{"index.html": true}
	if err := ValidateManifest(valid, assets); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		dirs       []string
		permission bool
	}{
		{"traversal", []string{"books/../secret"}, true},
		{"absolute", []string{"/books"}, true},
		{"hidden", []string{".hidden"}, true},
		{"spaces", []string{"my books"}, true},
		{"duplicate", []string{"books", "books"}, true},
		{"nested overlap", []string{"books", "books/other"}, true},
		{"case overlap", []string{"Books", "books"}, true},
		{"no permission", []string{"books"}, false},
		{"too many", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			m.SharedDirectories = tc.dirs
			if !tc.permission {
				m.Permissions = []string{"storage"}
			}
			if err := ValidateManifest(m, assets); err == nil {
				t.Fatalf("accepted invalid shared directories: %v", tc.dirs)
			}
		})
	}
}

// The old 1 MiB aggregate limit was too small for creative community projects.
// Keep a bounded per-key limit and a per-app aggregate limit.
func TestPluginStorageExtendedQuota(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	a := validSample()
	if _, err := m.Install(sampleArchive(t, a, nil), a.Permissions); err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(strconv.Quote(strings.Repeat("a", 60000)))
	for i := 0; i < 23; i++ {
		if err := m.StorageSet(a.ID, fmt.Sprintf("project%02d", i), payload); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.StorageGet(a.ID, "project22"); err != nil {
		t.Fatal(err)
	}
	if err := m.StorageSet(a.ID, "too-big", json.RawMessage(strconv.Quote(strings.Repeat("b", 65535)))); err == nil {
		t.Fatal("individual value limit missing")
	}
}
