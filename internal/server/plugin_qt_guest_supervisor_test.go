package server

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func qtGuestTestSandboxSpec(t *testing.T) qtGuestLaunchSpec {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("trusted executable owner checks require root; exercised on Pi test hardware")
	}
	root := t.TempDir()
	app := filepath.Join(root, "untrusted-app")
	if err := os.Mkdir(app, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Game.qml"), []byte("import QtQuick\nItem {}\n"), 0444); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(root, "host-owned-guest-runner")
	if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0555); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "guest-wayland-0")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return qtGuestLaunchSpec{
		AppID: "official.mupi-lost-notes", AppRoot: app, Entry: "Game.qml",
		TrustedRunner: runner, WaylandSocket: socket,
		RenderNode: "/dev/null", MaxDuration: 30 * time.Second,
	}
}

func TestQtGuestSupervisorLaunchArgsKeepHostRunnerOutsideUntrustedApp(t *testing.T) {
	spec := qtGuestTestSandboxSpec(t)
	args, err := qtGuestSandboxArguments(spec, "mupi-qt-guest-test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, "\n")
	for _, want := range []string{
		"--property=PrivateNetwork=yes",
		"--property=PrivateDevices=yes",
		"--property=DynamicUser=yes",
		"--property=NoNewPrivileges=yes",
		"--property=CPUQuota=150%",
		"--property=MemoryMax=300M",
		"--property=RestrictAddressFamilies=AF_UNIX AF_NETLINK",
		"--property=BindReadOnlyPaths=" + spec.AppRoot + ":/app",
		"--property=BindReadOnlyPaths=" + spec.TrustedRunner + ":/run/qtguest/runner",
		"--property=BindPaths=" + spec.WaylandSocket + ":/run/qtguest/wayland-0",
		"--property=InaccessiblePaths=/etc/mupibox-ng ",
		"/run/qtguest/runner",
		"--volume",
		"/app/Game.qml",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("sandbox omitted: %q", want)
		}
	}
	for _, forbidden := range []string{
		"--property=PrivateNetwork=no", "QT_QPA_PLATFORM=eglfs",
		"native-session", "password", "spotify", "--property=BindPaths=" + spec.AppRoot,
	} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("sandbox leaked unsafe option %q", forbidden)
		}
	}
}

func TestQtGuestSupervisorRejectsUntrustedExecutableAndTraversal(t *testing.T) {
	base := qtGuestTestSandboxSpec(t)
	cases := []struct {
		name string
		edit func(*qtGuestLaunchSpec)
	}{
		{"runner-in-app", func(s *qtGuestLaunchSpec) {
			name := filepath.Join(s.AppRoot, "guest")
			_ = os.WriteFile(name, []byte("binary"), 0500)
			s.TrustedRunner = name
		}},
		{"relative-app-root", func(s *qtGuestLaunchSpec) { s.AppRoot = "app" }},
		{"path-traversal", func(s *qtGuestLaunchSpec) { s.Entry = "../Game.qml" }},
		{"qml-source-abs", func(s *qtGuestLaunchSpec) { s.Entry = "/etc/passwd" }},
		{"qml-symlink", func(s *qtGuestLaunchSpec) {
			path := filepath.Join(s.AppRoot, "Link.qml")
			_ = os.Symlink("Game.qml", path)
			s.Entry = "Link.qml"
		}},
		{"runner-symlink", func(s *qtGuestLaunchSpec) {
			target := s.TrustedRunner + ".link"
			_ = os.Symlink(s.TrustedRunner, target)
			s.TrustedRunner = target
		}},
		{"not-world-executable", func(s *qtGuestLaunchSpec) {
			_ = os.Chmod(s.TrustedRunner, 0500)
		}},
		{"writable-executable", func(s *qtGuestLaunchSpec) {
			_ = os.Chmod(s.TrustedRunner, 0777)
		}},
		{"writable-parent", func(s *qtGuestLaunchSpec) {
			dir := filepath.Join(filepath.Dir(s.TrustedRunner), "unsafe-parent")
			_ = os.Mkdir(dir, 0755)
			_ = os.Chmod(dir, 0777)
			runner := filepath.Join(dir, "runner")
			_ = os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0555)
			s.TrustedRunner = runner
		}},
		{"bad-render-device", func(s *qtGuestLaunchSpec) { s.RenderNode = s.TrustedRunner }},
		{"bad-socket", func(s *qtGuestLaunchSpec) { s.WaylandSocket = s.TrustedRunner }},
		{"over-limit-volume", func(s *qtGuestLaunchSpec) { s.Volume = 101 }},
		{"negative-volume", func(s *qtGuestLaunchSpec) { s.Volume = -1 }},
		{"max-runtime", func(s *qtGuestLaunchSpec) { s.MaxDuration = 2 * time.Hour }},
		{"empty-runtime", func(s *qtGuestLaunchSpec) { s.MaxDuration = 0 }},
		{"bad-id", func(s *qtGuestLaunchSpec) { s.AppID = "../../etc" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := base
			// Some cases mutate the test fixture file mode; use a fresh
			// fixture to avoid leaking permissions between independent tests.
			spec = qtGuestTestSandboxSpec(t)
			tc.edit(&spec)
			if _, err := qtGuestSandboxArguments(spec, "mupi-qt-guest-test"); err == nil {
				t.Fatal("unsafe Qt guest launch was accepted")
			}
		})
	}
}

func TestQtGuestSupervisorGuestLogsAreBounded(t *testing.T) {
	var log qtGuestBoundedLog
	noise := strings.Repeat("x", qtGuestLogLimit*4)
	for n := 0; n < 5; n++ {
		written, err := log.Write([]byte(noise))
		if err != nil || written != len(noise) {
			t.Fatalf("logging failed: %v / %d", err, written)
		}
	}
	if got := len(log.String()); got != qtGuestLogLimit {
		t.Fatalf("log grew beyond host quota: %d", got)
	}
}

func TestQtGuestSupervisorUsesRandomSystemdUnit(t *testing.T) {
	first, err := qtGuestUniqueUnit()
	if err != nil {
		t.Fatal(err)
	}
	second, err := qtGuestUniqueUnit()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) < 30 ||
		!strings.HasPrefix(first, "mupi-qt-guest-") {
		t.Fatal("unexpected/nonunique Qt guest unit identity")
	}
}
