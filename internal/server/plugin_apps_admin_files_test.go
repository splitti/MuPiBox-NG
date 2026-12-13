package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminScopedFileWriteReadAndTrash(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", folder)
	id := "community.admin-file-test"
	if err := os.MkdirAll(filepath.Join(folder, id, "books"), 0750); err != nil {
		t.Fatal(err)
	}
	root, err := openPluginSharedRoot(id)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dirs := []string{"books"}
	for _, name := range []string{"../etc/passwd", "books/../../evil.json", "other/x.json", "books/evil.html", "books/.secret.json"} {
		if adminFileAllowed(name, dirs) {
			t.Fatalf("unsafe file accepted: %q", name)
		}
	}
	if !adminFileAllowed("books/test/book.json", dirs) {
		t.Fatal("valid book rejected")
	}
	if adminValidateFileData("books/test/book.json", []byte("<script>x</script>")) == nil {
		t.Fatal("script accepted in JSON content")
	}
	if adminValidateFileData("books/test/01.jpg", []byte("not a jpeg")) == nil {
		t.Fatal("invalid JPEG signature accepted")
	}
	first := []byte("{\"title\":\"Hallo\"}")
	_, err = adminFileWrite(root, "books/test/book.json", first, "")
	if err != nil {
		t.Fatal(err)
	}
	read, rev, err := adminFileRead(root, "books/test/book.json")
	if err != nil || string(read) != string(first) || len(rev) != 64 {
		t.Fatalf("read: %s %s %v", read, rev, err)
	}
	if _, err = adminFileWrite(root, "books/test/book.json", first, ""); !errors.Is(err, errAdminConflict) {
		t.Fatalf("stale create accepted: %v", err)
	}
	next := []byte("{\"title\":\"Neu\"}")
	_, err = adminFileWrite(root, "books/test/book.json", next, rev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = adminFileTrash(root, "books/test", "", "WRONG"); err == nil {
		t.Fatal("trash bypassed confirmation")
	}
	token, err := adminFileTrash(root, "books/test", "", "test")
	if err != nil || len(token) != 24 {
		t.Fatalf("trash: %s %v", token, err)
	}
	if _, _, err = adminFileRead(root, "books/test/book.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("trashed book still visible: %v", err)
	}
	// A malicious SMB client cannot redirect the admin writer outside its
	// pinned app root, even if it plants a symlink under the approved folder.
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(folder, id, "books", "outside")); err != nil {
		t.Fatal(err)
	}
	_, err = adminFileWrite(root, "books/outside/book.json", first, "")
	if err == nil {
		t.Fatal("symlink escape was writable")
	}
	matches, err := os.ReadDir(outside)
	if err != nil || len(matches) != 0 {
		t.Fatal("external directory modified")
	}
}

// The real systemd namespace must permit the same scoped writes as the SDK.
func TestAdminSharedBackendSandboxHasNarrowWritePath(t *testing.T) {
	unit, err := os.ReadFile("../../deploy/mupibox-ng.service")
	if err != nil {
		t.Fatal(err)
	}
	found, hardened := false, false
	for _, line := range strings.Split(string(unit), "\n") {
		if strings.TrimSpace(line) == "ProtectSystem=strict" {
			hardened = true
		}
		if !strings.HasPrefix(line, "ReadWritePaths=") {
			continue
		}
		for _, raw := range strings.Fields(strings.TrimPrefix(line, "ReadWritePaths=")) {
			dir := strings.TrimPrefix(raw, "-")
			if dir == pluginSharedDirectory {
				found = true
			}
			if dir == "/" || dir == "/srv" || dir == "/srv/mupibox" {
				t.Fatalf("overbroad write path: %s", raw)
			}
		}
	}
	if !found || !hardened {
		t.Fatal("keep ProtectSystem=strict and allow only the CommunityApps subtree")
	}
	for _, name := range []string{"install-from-release.sh", "sync-runtime-systemd.sh"} {
		script, err := os.ReadFile("../../scripts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(script), "install -d -m 0775 -o mupibox -g mupibox "+pluginSharedDirectory) {
			t.Fatalf("%s must provision the share root", name)
		}
	}
}
