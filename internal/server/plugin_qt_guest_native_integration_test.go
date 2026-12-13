//go:build qtguest_hardware

package server

// Opt-in ARM hardware test: a real native Qt guest running inside a
// DynamicUser/PrivateNetwork/systemd sandbox connects by inherited pipes to
// the ACTUAL permission-checked Go SDK broker. Not part of production startup.
// Run the cross-compiled test binary only with the necessary staged paths.
import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQtGuestNativeRunnerWithRealGoBrokerOnPi(t *testing.T) {
	stage := os.Getenv("MUPIBOX_QT_GUEST_E2E_STAGE")
	socket := os.Getenv("MUPIBOX_QT_GUEST_E2E_WAYLAND_SOCKET")
	if stage == "" || socket == "" {
		t.Skip("requires staged guest and Wayland socket on Pi")
	}
	stage, err := filepath.Abs(stage)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"QtBrokerE2E.qml", "mupi-qt-guest-runner"} {
		path := filepath.Join(stage, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("missing regular test file: %s", path)
		}
	}
	if fi, err := os.Stat(socket); err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("missing private Wayland socket: %s", socket)
	}
	api, manager := sdkTestFixture(t, []string{"controller", "storage", "device-status", "audio"})
	t.Cleanup(api.stopPiano)
	ctx, cancel := context.WithTimeout(context.Background(), 27*time.Second)
	defer cancel()

	unit := fmt.Sprintf("mupi-qt-livebroker-%d", os.Getpid())
	t.Cleanup(func() {
		stop := exec.Command("systemctl", "stop", unit)
		_ = stop.Run()
	})
	properties := []string{
		"DynamicUser=yes", "PrivateNetwork=yes", "PrivateDevices=yes",
		"ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes",
		"NoNewPrivileges=yes", "CapabilityBoundingSet=",
		"RestrictAddressFamilies=AF_UNIX AF_NETLINK",
		"MemoryMax=300M", "TasksMax=70", "RuntimeMaxSec=22",
		"RuntimeDirectory=qtguest",
		"BindReadOnlyPaths=" + stage + ":/app",
		"BindPaths=" + socket + ":/run/qtguest/wayland-0",
		"DeviceAllow=/dev/dri/renderD128 rw",
		"SupplementaryGroups=render",
		"BindPaths=/dev/dri/renderD128:/dev/dri/renderD128",
		"InaccessiblePaths=/etc/mupibox-ng /var/lib/mupibox-ng /opt/mupibox-release /srv/mupibox /mnt /media /var/backups /etc/ssh /root",
	}
	args := []string{"--quiet", "--wait", "--collect", "--pipe", "--unit=" + unit}
	for _, p := range properties {
		args = append(args, "-p", p)
	}
	args = append(args, "/usr/bin/env",
		"XDG_RUNTIME_DIR=/run/qtguest", "WAYLAND_DISPLAY=wayland-0",
		"QT_QPA_PLATFORM=wayland", "QSG_RHI_BACKEND=opengl", "QSG_INFO=1",
		"QT_WAYLAND_DISABLE_WINDOWDECORATION=1",
		"/app/mupi-qt-guest-runner", "/app/QtBrokerE2E.qml")
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	guestRequests, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	guestReplies, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var guestLog bytes.Buffer
	cmd.Stderr = &guestLog
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	brokerDone := make(chan error, 1)
	go func() {
		defer guestReplies.Close()
		brokerDone <- api.serveQtGuestIPC(ctx, guestRequests, guestReplies,
			manager, "community.tictactoe")
	}()
	select {
	case brokerErr := <-brokerDone:
		if brokerErr != nil {
			t.Errorf("Go guest IPC rejected session: %v", brokerErr)
		}
	case <-ctx.Done():
		t.Fatal("native guest SDK did not complete within deadline")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("native guest exited abnormally: %v\n%s", err, guestLog.String())
	}
	log := guestLog.String()
	for _, must := range []string{
		"QT_BROKER_E2E_OK",
		"QT_BROKER_E2E_REPLY method=host.context status=200",
		"QT_BROKER_E2E_REPLY method=device.info status=200",
		"QT_BROKER_E2E_REPLY method=storage.set status=200",
		"QT_BROKER_E2E_REPLY method=storage.get status=200",
		"QT_BROKER_E2E_REPLY method=spotify.credentials status=403",
		"QT_BROKER_E2E_REPLY method=audio.sample.stop status=200",
		"QT_BROKER_E2E_REPLY method=audio.note status=200",
		"OpenGL VENDOR: Broadcom RENDERER: V3D",
	} {
		if !strings.Contains(log, must) {
			t.Errorf("missing native/Go IPC proof %q\nLog tail: %.2400s", must, log)
		}
	}
	if strings.Contains(log, "QT_BROKER_E2E_FAILED") ||
		strings.Contains(log, "QT_BROKER_E2E_SECRET_LEAK") ||
		strings.Contains(log, "QT_GUEST_BROKER_ERROR") {
		t.Errorf("native guest failed or leaked: %.2400s", log)
	}
	raw, err := manager.StorageGet("community.tictactoe", "guest-e2e")
	if err != nil || !bytes.Contains(raw, []byte("only-this-app")) {
		t.Errorf("scoped SDK storage did not persist: %v %s", err, raw)
	}
	t.Logf("Hardware broker proof OK: %s", log)
}
