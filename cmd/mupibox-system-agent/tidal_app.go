package main

// The unofficial TIDAL service. The agent takes five fixed
// orders and no parameters. It writes nothing itself: a unit of its own
// installs the packages, an unprivileged user builds and runs them. No unit
// file is left behind, so a release without this function starts nothing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"mupibox/internal/tidalapp"
)

const (
	tidalServiceUnit = "mupibox-tidal-app.service"
	tidalSetupUnit   = "mupibox-tidal-app-setup.service"
	tidalBuildUnit   = "mupibox-tidal-app-build.service"
	tidalLoginName   = "mupibox-tidal-app-login"
	tidalBuildName   = "mupibox-tidal-app-build"
	tidalPython      = "/usr/bin/python3"
)

var tidalMu sync.Mutex

// tidalAgent is this program in the running release.
var tidalAgent = "/opt/mupibox-release/current/bin/mupibox-system-agent"

// Both kinds of units see the system read-only and nothing of the family.
var tidalCommonProperties = []string{
	"ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "PrivateDevices=yes", "ProtectProc=invisible",
	"NoNewPrivileges=yes", "RestrictSUIDSGID=yes", "LockPersonality=yes", "RestrictRealtime=yes", "RestrictNamespaces=yes",
	"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes",
	"ProtectClock=yes", "ProtectHostname=yes",
	"InaccessiblePaths=-/etc/mupibox-ng -/var/lib/mupibox-ng -/srv -/mnt -/media -/boot",
}

func tidalUnitArguments(unit, description string, options, properties []string, order ...string) []string {
	args := append([]string{"--quiet", "--unit=" + unit, "--description=" + description}, options...)
	for _, property := range append(append([]string{}, tidalCommonProperties...), properties...) {
		args = append(args, "--property="+property)
	}
	return append(append(args, tidalAgent), order...)
}

func tidalServiceArguments() []string {
	return tidalUnitArguments(tidalServiceUnit, "MuPiBox TIDAL (unofficial)", []string{"--collect"}, []string{
		"DynamicUser=yes", "SupplementaryGroups=mupibox", "CapabilityBoundingSet=",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"StateDirectory=" + tidalLoginName, "StateDirectoryMode=0700",
		"RuntimeDirectory=mupibox-tidal-app", "RuntimeDirectoryMode=0750", "UMask=0077",
		"MemoryMax=200M", "TasksMax=64", "OOMScoreAdjust=500", "Nice=5",
		"Restart=on-failure", "RestartSec=10s", "TimeoutStopSec=5s", "StandardOutput=null", "StandardError=null",
		// Ends with the core, which asks for it again when it is wanted.
		"BindsTo=mupibox-ng.service", "After=mupibox-ng.service network.target",
	}, "--tidal-app", "serve")
}

func tidalSetupArguments(order string) []string {
	options := []string{}
	if order == "purge" {
		options = append(options, "--wait")
	}
	return tidalUnitArguments(tidalSetupUnit, "MuPiBox TIDAL "+order, options, []string{
		"ReadWritePaths=/var/lib", "CapabilityBoundingSet=CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE",
		"RestrictAddressFamilies=AF_UNIX", "RuntimeMaxSec=20min", "Nice=10", "UMask=0022",
	}, "--tidal-app", order)
}

func tidalBuildArguments() []string {
	return tidalUnitArguments(tidalBuildUnit, "MuPiBox TIDAL packages", []string{"--collect", "--wait"}, []string{
		"DynamicUser=yes", "CapabilityBoundingSet=", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"StateDirectory=" + tidalBuildName, "StateDirectoryMode=0700", "UMask=0022",
		"MemoryMax=400M", "TasksMax=128", "OOMScoreAdjust=800", "RuntimeMaxSec=15min", "Nice=10",
	}, "--tidal-app", "build")
}

func tidalFingerprint() string {
	python, err := filepath.EvalSymlinks(tidalPython)
	if err != nil {
		return ""
	}
	return tidalapp.Fingerprint(python)
}

func tidalInstalledIn(dir, fingerprint string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "fingerprint"))
	if err != nil || fingerprint == "" || string(raw) != fingerprint {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "venv/bin/python"))
	return err == nil
}

func tidalUnitState(ctx context.Context, unit string) string {
	out, _ := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "-p", "ActiveState", "--value", unit).Output()
	return strings.TrimSpace(string(out))
}

func tidalStatus(ctx context.Context) tidalapp.Status {
	status := tidalapp.Status{Installed: tidalInstalledIn(tidalapp.Runtime, tidalFingerprint())}
	status.Running = tidalUnitState(ctx, tidalServiceUnit) == "active"
	switch tidalUnitState(ctx, tidalSetupUnit) {
	case "activating", "active", "deactivating", "reloading":
		status.Busy = true
	case "failed":
		status.Failed = true
		if raw, err := os.ReadFile(filepath.Join(tidalapp.Runtime, "reason")); err == nil {
			switch reason := string(raw); reason {
			case "python", "build", "files":
				status.Reason = reason
			}
		}
	}
	return status
}

func handleTIDALApp(action string) (string, error) {
	tidalMu.Lock()
	defer tidalMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	status := tidalStatus(ctx)
	if action != "tidal-app-status" && action != "tidal-app-stop" && status.Busy {
		return "", errors.New("the TIDAL installation is still running")
	}
	var err error
	switch action {
	case "tidal-app-status":
	case "tidal-app-install":
		_ = exec.CommandContext(ctx, "/usr/bin/systemctl", "reset-failed", tidalSetupUnit).Run()
		if !status.Installed {
			err = runCommand(ctx, "systemd-run", tidalSetupArguments("install")...)
		}
	case "tidal-app-start":
		if !status.Installed {
			return "", errors.New("the TIDAL service is not installed")
		}
		if !status.Running {
			_ = exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", tidalServiceUnit).Run()
			err = runCommand(ctx, "systemd-run", tidalServiceArguments()...)
		}
	case "tidal-app-stop":
		// A unit that does not exist is as good as stopped.
		_ = exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", tidalServiceUnit).Run()
		if state := tidalUnitState(ctx, tidalServiceUnit); state == "active" || state == "activating" {
			err = errors.New("the TIDAL service did not stop")
		}
	case "tidal-app-purge":
		_ = exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", tidalServiceUnit).Run()
		_ = exec.CommandContext(ctx, "/usr/bin/systemctl", "reset-failed", tidalSetupUnit).Run()
		err = runCommand(ctx, "systemd-run", tidalSetupArguments("purge")...)
	default:
		return "", errors.New("unknown TIDAL order")
	}
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(tidalStatus(ctx))
	return string(raw), err
}

// runTIDALApp is what the units above execute.
func runTIDALApp(args []string) (bool, error) {
	if len(args) != 2 || args[0] != "--tidal-app" {
		return false, nil
	}
	root := os.Geteuid() == 0
	switch {
	case args[1] == "install" && root:
		return true, tidalInstall("/var/lib", tidalFingerprint(), func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
			defer cancel()
			return runCommand(ctx, "systemd-run", tidalBuildArguments()...)
		})
	case args[1] == "purge" && root:
		return true, tidalPurge("/var/lib")
	case args[1] == "build" && !root:
		return true, tidalBuild(os.Getenv("STATE_DIRECTORY"))
	case args[1] == "serve" && !root:
		python := filepath.Join(tidalapp.Runtime, "venv/bin/python")
		return true, syscall.Exec(python, []string{python, "-I", "-B", "-c", tidalapp.Service}, []string{
			"PATH=/usr/bin:/bin", "LANG=C.UTF-8",
			"STATE_DIRECTORY=" + os.Getenv("STATE_DIRECTORY"), "RUNTIME_DIRECTORY=" + os.Getenv("RUNTIME_DIRECTORY"),
		})
	}
	return true, errors.New("unknown TIDAL order")
}

// tidalBuild loads the packages without any privilege. Each has to match its
// checksum in the lock files.
func tidalBuild(state string) error {
	if !filepath.IsAbs(state) {
		return errors.New("no build directory")
	}
	venv, temp := filepath.Join(state, "venv"), filepath.Join(state, "tmp")
	for _, dir := range []string{venv, temp} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.Mkdir(temp, 0o700); err != nil {
		return err
	}
	locks := map[string]string{"build.lock": tidalapp.BuildRequirements, "requirements.lock": tidalapp.Requirements}
	for name, content := range locks {
		if err := os.WriteFile(filepath.Join(state, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	python := filepath.Join(venv, "bin/python")
	pip := []string{python, "-m", "pip", "--isolated", "install", "--index-url", "https://pypi.org/simple", "--require-hashes",
		"--disable-pip-version-check", "--no-cache-dir", "--no-compile", "--timeout", "20", "--retries", "2"}
	for _, step := range [][]string{
		{tidalPython, "-m", "venv", venv},
		append(append([]string{}, pip...), "--only-binary=:all:", "-r", filepath.Join(state, "build.lock")),
		append(append([]string{}, pip...), "--use-pep517", "--no-build-isolation", "--only-binary=:all:", "--no-binary=pyaes,ratelimit",
			"-r", filepath.Join(state, "requirements.lock")),
		{python, "-m", "pip", "--isolated", "check"},
		{python, "-I", "-c", "import tidalapi"},
	} {
		command := exec.Command(step[0], step[1:]...)
		// pip reads /etc/pip.conf even when isolated: Raspberry Pi OS names a
		// second package source there.
		command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + state, "TMPDIR=" + temp, "PIP_CONFIG_FILE=/dev/null"}
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		if err := command.Run(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(step[0]), err)
		}
	}
	return nil
}

// tidalInstall takes over what the unprivileged user has built. The old
// packages stay until the new ones are complete.
func tidalInstall(base, fingerprint string, build func() error) (err error) {
	target := filepath.Join(base, filepath.Base(tidalapp.Runtime))
	private := filepath.Join(base, "private", tidalBuildName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	reason := "python"
	clean := func() error {
		return errors.Join(os.RemoveAll(private), os.RemoveAll(filepath.Join(base, tidalBuildName)), os.RemoveAll(filepath.Join(target, "venv.new")))
	}
	defer func() {
		err = errors.Join(err, clean())
		if err != nil {
			_ = os.WriteFile(filepath.Join(target, "reason"), []byte(reason), 0o644)
		} else {
			err = os.RemoveAll(filepath.Join(target, "reason"))
		}
	}()
	if fingerprint == "" {
		return errors.New("Python is missing")
	}
	reason = "files"
	if err := clean(); err != nil {
		return err
	}
	reason = "build"
	if err := build(); err != nil {
		return err
	}
	reason = "files"
	fresh := filepath.Join(target, "venv.new")
	if err := copyTIDALPackages(filepath.Join(private, "venv"), fresh); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(fresh, "bin/python")); err != nil {
		return err
	}
	if err := errors.Join(os.RemoveAll(filepath.Join(target, "fingerprint")), os.RemoveAll(filepath.Join(target, "venv"))); err != nil {
		return err
	}
	if err := os.Rename(fresh, filepath.Join(target, "venv")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(target, "fingerprint"), []byte(fingerprint), 0o644)
}

// copyTIDALPackages copies files, directories and links. New files belong to
// root and nobody else can write them; links are copied, never followed.
func copyTIDALPackages(from, to string) error {
	if info, err := os.Lstat(from); err != nil {
		return err
	} else if !info.IsDir() {
		return errors.New("the packages are not a directory")
	}
	root, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer root.Close()
	return filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, name)
		switch entry.Type() {
		case os.ModeDir:
			return os.Mkdir(target, 0o755)
		case os.ModeSymlink:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case 0:
			content, err := root.ReadFile(name)
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return os.WriteFile(target, content, 0o644|info.Mode().Perm()&0o111)
		}
		return fmt.Errorf("unexpected file %s", name)
	})
}

// tidalPurge removes packages and sign-in, and nothing of the earlier private
// test in /opt/mupibox-tidal.
func tidalPurge(base string) error {
	var err error
	for _, name := range []string{
		filepath.Base(tidalapp.Runtime), tidalLoginName, filepath.Join("private", tidalLoginName),
		tidalBuildName, filepath.Join("private", tidalBuildName),
	} {
		err = errors.Join(err, os.RemoveAll(filepath.Join(base, name)))
	}
	return err
}
