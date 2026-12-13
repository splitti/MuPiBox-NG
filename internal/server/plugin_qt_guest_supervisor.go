package server

// Native Qt guest supervisor prototype. NOT registered as a production route.
// The privileged launcher is a future system-agent integration; the running
// mupibox-ng (User=mupibox) MUST NOT be granted broad systemd management
// privileges solely to use this prototype.
//
// All guest QML is executed in a separate DynamicUser systemd service.
// The executable comes from a trusted, root-owned host location OUTSIDE the
// untrusted app content directory. Only the app QML/art is mounted at /app.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

const qtGuestLogLimit = 48 << 10
const qtGuestMaxSession = 90 * time.Minute

type qtGuestLaunchSpec struct {
	AppID         string
	AppRoot       string
	Entry         string
	Volume        int // trusted parent percentage, default zero (silent)
	TrustedRunner string
	WaylandSocket string
	RenderNode    string
	MaxDuration   time.Duration
}

// qtGuestBoundedLog drops excess guest stderr. QML is attacker-controlled and
// can spam console.log; unbounded bytes.Buffer would enable host memory DoS.
type qtGuestBoundedLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (l *qtGuestBoundedLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(b)
	remaining := qtGuestLogLimit - l.data.Len()
	if remaining > 0 {
		if len(b) < remaining {
			remaining = len(b)
		}
		_, _ = l.data.Write(b[:remaining])
	}
	return n, nil
}
func (l *qtGuestBoundedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.String()
}

func qtGuestPath(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\n\r:") ||
		filepath.Clean(path) != path {
		return "", errors.New("Qt guest needs a canonical absolute path")
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Qt guest path is absent or a symlink")
	}
	return path, nil
}

func qtGuestSandboxArguments(spec qtGuestLaunchSpec, unit string) ([]string, error) {
	if !pluginapps.CheckID(spec.AppID) {
		return nil, errors.New("invalid Qt app ID")
	}
	if !strings.HasPrefix(unit, "mupi-qt-guest-") || len(unit) > 70 ||
		strings.ContainsAny(unit, "/ \r\n:") {
		return nil, errors.New("invalid Qt guest systemd unit")
	}
	if spec.Volume < 0 || spec.Volume > 100 {
		return nil, errors.New("Qt guest requested volume outside 0..100")
	}
	if spec.MaxDuration < time.Second || spec.MaxDuration > qtGuestMaxSession {
		return nil, errors.New("invalid Qt guest lifetime")
	}
	if spec.Entry == "" || strings.ContainsAny(spec.Entry, "/\\\x00:") ||
		strings.HasPrefix(spec.Entry, ".") ||
		!strings.HasSuffix(spec.Entry, ".qml") {
		return nil, errors.New("unsafe Qt guest QML entry name")
	}
	appDir, err := qtGuestPath(spec.AppRoot)
	if err != nil {
		return nil, err
	}
	dirStat, err := os.Lstat(appDir)
	if err != nil || !dirStat.IsDir() {
		return nil, errors.New("Qt guest app root must be a directory")
	}
	entryPath := filepath.Join(appDir, spec.Entry)
	entryStat, err := os.Lstat(entryPath)
	if err != nil || !entryStat.Mode().IsRegular() {
		return nil, errors.New("Qt guest entry must be a regular QML file")
	}

	runner, err := qtGuestPath(spec.TrustedRunner)
	if err != nil {
		return nil, err
	}
	if runner == appDir || strings.HasPrefix(runner, appDir+string(filepath.Separator)) {
		return nil, errors.New("Qt guest executable must be outside the untrusted app root")
	}
	exeStat, err := os.Lstat(runner)
	if err != nil || !exeStat.Mode().IsRegular() || exeStat.Mode().Perm()&0005 != 0005 ||
		exeStat.Mode().Perm()&0022 != 0 {
		return nil, errors.New("Qt guest runner must be an executable non-writable regular file")
	}
	// A non-root-owned path can be replaced by the guest's app publisher.
	// The final release must also verify the binary signature/manifest.
	if !qtGuestTrustedFileOwner(exeStat) || !qtGuestTrustedRunnerParents(runner) {
		return nil, errors.New("Qt guest runner and its parent directories must be trusted")
	}
	socket, err := qtGuestPath(spec.WaylandSocket)
	if err != nil {
		return nil, err
	}
	socketStat, err := os.Lstat(socket)
	if err != nil || socketStat.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("Qt guest Wayland socket not available")
	}
	render, err := qtGuestPath(spec.RenderNode)
	if err != nil {
		return nil, err
	}
	drmStat, err := os.Lstat(render)
	if err != nil || drmStat.Mode()&os.ModeCharDevice == 0 {
		return nil, errors.New("Qt guest renderer must be a character device")
	}

	props := []string{
		"DynamicUser=yes", "PrivateNetwork=yes", "PrivateDevices=yes",
		"ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes",
		"NoNewPrivileges=yes", "CapabilityBoundingSet=",
		"RestrictAddressFamilies=AF_UNIX AF_NETLINK",
		"MemoryMax=300M", "TasksMax=70", "CPUQuota=150%",
		"RuntimeMaxSec=" + fmt.Sprintf("%ds", int(spec.MaxDuration.Seconds())),
		"RuntimeDirectory=qtguest",
		"BindReadOnlyPaths=" + appDir + ":/app",
		"BindReadOnlyPaths=" + runner + ":/run/qtguest/runner",
		"BindPaths=" + socket + ":/run/qtguest/wayland-0",
		"DeviceAllow=" + render + " rw",
		"SupplementaryGroups=render",
		"BindPaths=" + render + ":" + render,
		"InaccessiblePaths=/etc/mupibox-ng /var/lib/mupibox-ng /opt/mupibox-release /srv/mupibox /mnt /media /var/backups /etc/ssh /root",
	}
	args := []string{"--quiet", "--wait", "--collect", "--pipe", "--unit=" + unit}
	for _, property := range props {
		args = append(args, "--property="+property)
	}
	return append(args,
		"/usr/bin/env",
		"XDG_RUNTIME_DIR=/run/qtguest", "WAYLAND_DISPLAY=wayland-0",
		"QT_QPA_PLATFORM=wayland", "QSG_RHI_BACKEND=opengl", "QSG_INFO=1",
		"QT_WAYLAND_DISABLE_WINDOWDECORATION=1",
		"/run/qtguest/runner", "--volume", strconv.Itoa(spec.Volume), "/app/"+spec.Entry), nil
}

// qtGuestTrustedFileOwner rejects an untrusted user-installed guest runner.
// UID from syscall.Stat_t is platform-specific; the Debian/ARM hosts use Linux.
func qtGuestTrustedFileOwner(info os.FileInfo) bool {
	return qtGuestRootOwned(info.Sys())
}

// Check every resolved ancestor of the trusted executable, not merely its
// inode. Otherwise a writable parent folder could replace a root-owned
// runner immediately after our Lstat before systemd bind-mounts it.
// Root-owned sticky shared directories (notably /tmp in hardware tests)
// cannot be used by an unrelated user to replace root-owned entries.
func qtGuestTrustedRunnerParents(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for dir := filepath.Dir(resolved); ; dir = filepath.Dir(dir) {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || !qtGuestTrustedFileOwner(fi) {
			return false
		}
		if fi.Mode().Perm()&0022 != 0 && fi.Mode()&os.ModeSticky == 0 {
			return false
		}
		if dir == string(filepath.Separator) {
			return true
		}
	}
}

func qtGuestUnitStop(unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "stop", unit).Run()
}

func qtGuestUniqueUnit() (string, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return "mupi-qt-guest-" + hex.EncodeToString(nonce), nil
}

// runQtGuestSandbox is the trusted parent process lifecycle proof.
// It is intentionally NOT accessible from web routes or the existing
// catalog. The actual production system-agent/compositor handoff remains
// a separate approval gate.
func (a *API) runQtGuestSandbox(ctx context.Context, manager *pluginapps.Manager, spec qtGuestLaunchSpec) error {
	if manager == nil {
		return errors.New("Qt guest manager missing")
	}
	unit, err := qtGuestUniqueUnit()
	if err != nil {
		return err
	}
	args, err := qtGuestSandboxArguments(spec, unit)
	if err != nil {
		return err
	}
	sessionCtx, cancel := context.WithTimeout(ctx, spec.MaxDuration)
	defer cancel()

	cmd := exec.CommandContext(sessionCtx, "systemd-run", args...)
	guestRequests, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	guestReplies, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	var guestLog qtGuestBoundedLog
	cmd.Stderr = &guestLog

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Qt guest sandbox start: %w", err)
	}
	// Cancelled app, parental lock, Back action and backend shutdown must
	// kill the whole transient unit; cancelling the systemd-run CLI alone
	// is NOT sufficient to stop the separately managed Qt process.
	var stopOnce sync.Once
	stopUnit := func() { stopOnce.Do(func() { _ = qtGuestUnitStop(unit) }) }
	stopOnCancel := context.AfterFunc(sessionCtx, stopUnit)
	defer func() {
		stopOnCancel()
		stopUnit()
	}()

	brokerDone := make(chan error, 1)
	go func() {
		defer guestReplies.Close()
		brokerDone <- a.serveQtGuestIPC(sessionCtx, guestRequests, guestReplies, manager, spec.AppID)
	}()
	var brokerError error
	select {
	case brokerError = <-brokerDone:
		if brokerError != nil {
			stopUnit()
		}
	case <-sessionCtx.Done():
		stopUnit()
		brokerError = <-brokerDone // closing the pipe unblocks the broker
	}
	// We cannot leave a stuck guest after a successful but forged app.exit.
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	var processErr error
	select {
	case processErr = <-finished:
	case <-time.After(1800 * time.Millisecond):
		stopUnit()
		select {
		case processErr = <-finished:
		case <-time.After(3 * time.Second):
			processErr = errors.New("Qt guest systemd unit did not stop")
		}
	}
	if err := sessionCtx.Err(); err != nil {
		return fmt.Errorf("Qt guest session interrupted: %w", err)
	}
	if brokerError != nil {
		return fmt.Errorf("Qt guest IPC failure: %w", brokerError)
	}
	if processErr != nil {
		// Never return unbounded arbitrary QML console logs.
		return fmt.Errorf("Qt guest process failed: %w (bounded log: %.512s)", processErr, guestLog.String())
	}
	return nil
}
