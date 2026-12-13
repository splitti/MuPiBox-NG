package server

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBrowserTerminalProfileRequiresTrustedRootOwnedFile(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "shell-init.bash")
	fallback := []string{"--noprofile", "--norc", "-i"}
	if got := browserTerminalBashArgs(profile); !reflect.DeepEqual(got, fallback) {
		t.Fatalf("missing profile: got %q", got)
	}
	if err := os.WriteFile(profile, []byte("# safe test profile\n"), 0644); err != nil {
		t.Fatal(err)
	}
	trusted := []string{"--noprofile", "--rcfile", profile, "-i"}
	want := fallback
	if os.Geteuid() == 0 {
		want = trusted
	}
	if got := browserTerminalBashArgs(profile); !reflect.DeepEqual(got, want) {
		t.Fatalf("regular profile: got %q want %q", got, want)
	}
	if err := os.Chmod(profile, 0666); err != nil {
		t.Fatal(err)
	}
	if got := browserTerminalBashArgs(profile); !reflect.DeepEqual(got, fallback) {
		t.Fatalf("writable profile should not be sourced: got %q", got)
	}
	if err := os.Chmod(profile, 0644); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "symlink")
	if err := os.Symlink(profile, symlink); err != nil {
		t.Fatal(err)
	}
	if got := browserTerminalBashArgs(symlink); !reflect.DeepEqual(got, fallback) {
		t.Fatalf("symlink profile should not be sourced: got %q", got)
	}
}
