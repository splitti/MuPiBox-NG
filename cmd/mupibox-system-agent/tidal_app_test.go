package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTIDALUnitsRunWithoutPrivileges(t *testing.T) {
	for name, args := range map[string][]string{"service": tidalServiceArguments(), "build": tidalBuildArguments()} {
		for _, want := range []string{"--property=DynamicUser=yes", "--property=CapabilityBoundingSet=", "--property=NoNewPrivileges=yes",
			"--property=ProtectSystem=strict", "--property=InaccessiblePaths=-/etc/mupibox-ng -/var/lib/mupibox-ng -/srv -/mnt -/media -/boot"} {
			if !slices.Contains(args, want) {
				t.Errorf("%s misses %s", name, want)
			}
		}
	}
	service := strings.Join(tidalServiceArguments(), "\n")
	if !strings.Contains(service, "BindsTo=mupibox-ng.service") || !strings.HasSuffix(service, "--tidal-app\nserve") {
		t.Fatal(service)
	}
	// The setup runs as root and has no network of its own.
	if setup := strings.Join(tidalSetupArguments("install"), "\n"); !strings.Contains(setup, "RestrictAddressFamilies=AF_UNIX\n") {
		t.Fatal(setup)
	}
}

func fakeTIDALBuild(t *testing.T, base, content string) func() error {
	return func() error {
		venv := filepath.Join(base, "private", tidalBuildName, "venv")
		if err := os.MkdirAll(filepath.Join(venv, "bin"), 0o777); err != nil {
			t.Fatal(err)
		}
		secret := filepath.Join(base, "secret")
		return errors.Join(
			os.WriteFile(filepath.Join(venv, "module.py"), []byte(content), 0o666),
			os.WriteFile(filepath.Join(venv, "bin/python"), nil, 0o777),
			os.WriteFile(secret, []byte("secret"), 0o600),
			os.Symlink(secret, filepath.Join(venv, "link")))
	}
}

func TestTIDALInstallKeepsTheOldPackagesUntilTheNewOnesWork(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "mupibox-tidal-app")
	if err := tidalInstall(base, "one", fakeTIDALBuild(t, base, "first")); err != nil {
		t.Fatal(err)
	}
	if !tidalInstalledIn(target, "one") || tidalInstalledIn(target, "two") || tidalInstalledIn(target, "") {
		t.Fatal("fingerprint not honoured")
	}
	info, err := os.Lstat(filepath.Join(target, "venv/module.py"))
	if err != nil || info.Mode().Perm()&0o022 != 0 {
		t.Fatalf("writable by others: %v %v", info, err)
	}
	if info, err = os.Lstat(filepath.Join(target, "venv/link")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link was followed: %v %v", info, err)
	}
	if err := tidalInstall(base, "two", func() error { return errors.New("no network") }); err == nil {
		t.Fatal("failed build accepted")
	}
	if raw, _ := os.ReadFile(filepath.Join(target, "reason")); string(raw) != "build" {
		t.Fatalf("reason %q", raw)
	}
	if !tidalInstalledIn(target, "one") {
		t.Fatal("old packages lost")
	}
	if err := tidalInstall(base, "two", fakeTIDALBuild(t, base, "second")); err != nil || !tidalInstalledIn(target, "two") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "private", tidalBuildName)); !os.IsNotExist(err) {
		t.Fatal("build directory left behind")
	}
}

func TestTIDALPurgeRemovesOnlyItsOwnFiles(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"mupibox-tidal-app", "private/" + tidalLoginName, "mupibox-ng", "mupibox-ng-tidal", "private/other"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := tidalPurge(base); err != nil {
		t.Fatal(err)
	}
	for name, kept := range map[string]bool{"mupibox-tidal-app": false, "private/" + tidalLoginName: false,
		"mupibox-ng": true, "mupibox-ng-tidal": true, "private/other": true} {
		if _, err := os.Stat(filepath.Join(base, name)); (err == nil) != kept {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTIDALOrdersAreFixed(t *testing.T) {
	if _, err := handleTIDALApp("tidal-app-install; reboot"); err == nil {
		t.Fatal("unknown order accepted")
	}
	if handled, _ := runTIDALApp([]string{"--links-browser"}); handled {
		t.Fatal("foreign argument taken")
	}
	if handled, err := runTIDALApp([]string{"--tidal-app", "shell"}); !handled || err == nil {
		t.Fatal("unknown order accepted")
	}
}

func TestTIDALInstallRefusesALinkInsteadOfPackages(t *testing.T) {
	base := t.TempDir()
	err := tidalInstall(base, "one", func() error {
		private := filepath.Join(base, "private", tidalBuildName)
		return errors.Join(os.MkdirAll(private, 0o755), os.MkdirAll(filepath.Join(base, "other/bin"), 0o755),
			os.WriteFile(filepath.Join(base, "other/bin/python"), nil, 0o755),
			os.Symlink(filepath.Join(base, "other"), filepath.Join(private, "venv")))
	})
	if err == nil || tidalInstalledIn(filepath.Join(base, "mupibox-tidal-app"), "one") {
		t.Fatal("link taken over", err)
	}
}
