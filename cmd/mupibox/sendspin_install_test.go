package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The installer runs after every update. If it expects another version than
// the release carries, it stops before it installs the player's libraries.
func TestSendspinInstallerAcceptsTheShippedVersion(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	shipped := strings.TrimSpace(read("release/versions/sendspin-version.txt"))
	if built := regexp.MustCompile(`(?m)^readonly VERSION=(\S+)$`).FindStringSubmatch(read("scripts/build-sendspin-player.sh")); built == nil || built[1] != shipped {
		t.Fatalf("build script makes %v, release ships %q", built, shipped)
	}

	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	install := func(version string) (string, error) {
		root := t.TempDir()
		write(filepath.Join(root, "scripts", "install-sendspin-player.sh"), read("scripts/install-sendspin-player.sh"))
		write(filepath.Join(root, "bin", "sendspin-player"), "#!/bin/sh\n")
		write(filepath.Join(root, "bin", "sendspin-version"), version+"\n")
		write(filepath.Join(root, "LICENSES", "sendspin-dependencies.txt"), "notices\n")
		// Every library is installed; a package change would be visible.
		write(filepath.Join(root, "stub", "uname"), "#!/bin/sh\necho aarch64\n")
		write(filepath.Join(root, "stub", "dpkg-query"), "#!/bin/sh\necho 'install ok installed'\n")
		write(filepath.Join(root, "stub", "apt-get"), "#!/bin/sh\necho apt-get called >&2\nexit 1\n")
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "install-sendspin-player.sh"))
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(root, "stub")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := install(shipped); err != nil {
		t.Fatalf("shipped version %s rejected: %v: %s", shipped, err, out)
	}
	if out, err := install("v0.0.0-other"); err == nil || !strings.Contains(out, "incompatible") {
		t.Fatalf("foreign version accepted: %v: %s", err, out)
	}
}
