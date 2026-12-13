package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLocalMediaRemovalRejectsReplacedParent(t *testing.T) {
	rootPath := t.TempDir()
	parent := filepath.Join(rootPath, "album")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "track"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	removed, err := removeLocalMedia(root, "album/track", func() error {
		if err := os.Rename(parent, parent+"-old"); err != nil {
			return err
		}
		if err := os.Mkdir(parent, 0700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(parent, "track"), []byte("replacement"), 0600)
	})
	if err == nil || removed != 0 {
		t.Fatalf("removed=%d, error=%v", removed, err)
	}
	for path, want := range map[string]string{
		filepath.Join(parent, "track"):        "replacement",
		filepath.Join(parent+"-old", "track"): "original",
	} {
		got, err := os.ReadFile(path)
		if string(got) != want || err != nil {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}

func TestLocalMediaRemovalReportsPartialProgress(t *testing.T) {
	rootPath := t.TempDir()
	for _, name := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(rootPath, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.Open(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	remaining := 10
	first, err := inspectLocalMediaRemoval(root, "first", &remaining, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := inspectLocalMediaRemoval(root, "second", &remaining, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(rootPath, "second"), filepath.Join(rootPath, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "second"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	count := 0
	if err := first.remove(root, &count); err != nil {
		t.Fatal(err)
	}
	if err := second.remove(root, &count); err == nil || count != 1 {
		t.Fatalf("removed=%d error=%v", count, err)
	}
	if got, err := os.ReadFile(filepath.Join(rootPath, "second")); err != nil || string(got) != "replacement" {
		t.Fatalf("%q %v", got, err)
	}
}

// mupibox-ng.service runs with RestrictSUIDSGID=true; systemd then blocks
// openat2 with ENOSYS, which broke the Admin file manager on every real box
// while CI stayed green. The resolver must not depend on openat2.
func TestLocalMediaResolverDoesNotUseOpenat2(t *testing.T) {
	src, err := os.ReadFile("local_media_fs_linux.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "unix.Openat2(") {
		t.Fatal("local media resolver calls openat2, which the service sandbox blocks")
	}
}

func TestOpenLocalMediaAtResolvesComponentsAndRejectsEscapes(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "a", "b", "c"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "a", "b", "c", "song.mp3"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.mp3"), []byte("s"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "a", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "a", "b", "c", "song.mp3"), filepath.Join(base, "a", "b", "c", "alias.mp3")); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	for _, name := range []string{"a/b/c/song.mp3", "a/b", "."} {
		f, err := openLocalMediaAt(root, name, unix.O_PATH)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		f.Close()
	}
	dir, err := openLocalMediaAt(root, "a/b/c", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := dir.Readdirnames(-1)
	dir.Close()
	if len(names) != 2 {
		t.Fatalf("listing = %v", names)
	}
	for _, name := range []string{"a/link/secret.mp3", "a/link", "a/b/c/alias.mp3", "../x", "a/../a", "a//b", "/etc"} {
		if f, err := openLocalMediaAt(root, name, unix.O_PATH); err == nil {
			f.Close()
			t.Fatalf("%q was resolved", name)
		}
	}
	if f, err := openLocalMediaAt(root, "a/link", unix.O_RDONLY|unix.O_DIRECTORY); err == nil {
		f.Close()
		t.Fatal("symlinked directory was opened for listing")
	}
}
