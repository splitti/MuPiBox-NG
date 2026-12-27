package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"mupibox/internal/memguard"
	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

var notesGuestMu sync.Mutex

func serveNotesGuest(connection net.Conn, id string, volume int) error {
	socket := qtguest.SocketPath(id)
	if socket == "" || volume < 0 || volume > 100 {
		return errors.New("invalid Lost Notes launch")
	}
	c, ok := connection.(*net.UnixConn)
	if !ok {
		return errors.New("Lost Notes requires local IPC")
	}
	// The previous guest may still be releasing GL buffers after Back.
	// Serialize handoffs, including a fast second selection in the menu.
	retryUntil := time.Now().Add(3500 * time.Millisecond)
	for !notesGuestMu.TryLock() {
		if time.Now().After(retryUntil) {
			return errors.New("Lost Notes is already running")
		}
		time.Sleep(45 * time.Millisecond)
	}
	defer notesGuestMu.Unlock()

	socketFile, err := openGuestSocket(c, socket)
	if err != nil {
		return err
	}
	defer socketFile.Close()
	runner, err := filepath.EvalSymlinks(qtguest.Runner)
	if err != nil {
		return err
	}
	runnerInfo, err := os.Stat(runner)
	if err != nil || !runnerInfo.Mode().IsRegular() || runnerInfo.Mode().Perm()&0022 != 0 ||
		runnerInfo.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("Lost Notes runner is not trusted")
	}
	render, err := os.Stat(qtguest.RenderNode)
	if err != nil || render.Mode()&os.ModeCharDevice == 0 {
		return errors.New("Lost Notes GPU is unavailable")
	}

	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(c).Encode(response{OK: true}); err != nil {
		return nil
	}
	app, err := receiveNotesAppRoot(c)
	if err != nil {
		return err
	}
	defer app.Close()

	f, err := c.File()
	if err != nil {
		return err
	}
	defer f.Close()
	_ = connection.SetDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
	defer cancel()
	go watchNotesConnection(ctx, cancel, int(f.Fd()))

	unit := "mupi-notes-guest-" + id + ".service"
	go watchGuestMemory(ctx, "Lost Notes", unit, cancel)
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run",
		"--quiet", "--wait", "--collect", "--pipe", "--unit="+unit,
		"--property=DynamicUser=yes", "--property=PrivateNetwork=yes", "--property=PrivateDevices=yes",
		"--property=ProtectSystem=strict", "--property=ProtectHome=yes", "--property=PrivateTmp=yes",
		"--property=NoNewPrivileges=yes", "--property=CapabilityBoundingSet=",
		"--property=RestrictAddressFamilies=AF_UNIX AF_NETLINK",
		"--property=MemoryMax=300M", "--property=OOMScoreAdjust=1000", "--property=TasksMax=70",
		"--property=ProtectProc=invisible", "--property=CPUQuota=150%",
		"--property=RuntimeMaxSec=90min", "--property=TimeoutStopSec=3s",
		"--property=BindsTo=mupibox-ui.service mupibox-system-agent.service",
		"--property=After=mupibox-ui.service mupibox-system-agent.service",
		"--property=RuntimeDirectory=mupibox-notes-guest", "--property=RuntimeDirectoryMode=0700",
		"--property=BindReadOnlyPaths="+notesFDPath(app)+":/app",
		"--property=BindReadOnlyPaths="+runner+":/run/mupibox-notes-guest/runner",
		"--property=BindPaths="+notesFDPath(socketFile)+":/run/mupibox-notes-guest/wayland-0",
		"--property=DeviceAllow="+qtguest.RenderNode+" rw",
		"--property=SupplementaryGroups=render",
		"--property=BindPaths="+qtguest.RenderNode+":"+qtguest.RenderNode,
		"--property=InaccessiblePaths=/etc/mupibox-ng /var/lib/mupibox-ng /opt/mupibox-release /srv/mupibox /mnt /media /var/backups /etc/ssh /root /run/mupibox-system-agent /run/mupibox-qt /run/mupibox-pipewire",
		"/usr/bin/env", "XDG_RUNTIME_DIR=/run/mupibox-notes-guest", "WAYLAND_DISPLAY=wayland-0",
		"QT_QPA_PLATFORM=wayland", "QT_QUICK_BACKEND=software", "QT_WAYLAND_DISABLE_WINDOWDECORATION=1",
		"/run/mupibox-notes-guest/runner", "--volume", strconv.Itoa(volume), "/app/"+pluginapps.NotesEntry)
	cmd.Stdin, cmd.Stdout = f, f

	// Complete the one control message before handing the stream to the
	// sandbox's fd pair. The guest SDK then uses the private stream directly.
	if err := json.NewEncoder(c).Encode(response{OK: true}); err != nil {
		return nil
	}
	defer func() {
		stop, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = exec.CommandContext(stop, "/usr/bin/systemctl", "stop", unit).Run()
	}()
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		log.Printf("Lost Notes sandbox exited: %v", err)
	}
	return nil
}

// openGuestSocket pins a socket that the caller itself created and opens it for
// the guest's own user.
func openGuestSocket(c *net.UnixConn, socket string) (*os.File, error) {
	socketFD, err := unix.Open(socket, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("app display socket not available")
	}
	socketFile := os.NewFile(uintptr(socketFD), socket)
	keep := false
	defer func() {
		if !keep {
			_ = socketFile.Close()
		}
	}()
	info, err := socketFile.Stat()
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("app display socket not available")
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	var peer *unix.Ucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if peerErr != nil || !ok || stat.Uid != peer.Uid || peer.Uid == 0 {
		return nil, errors.New("app display socket owner mismatch")
	}
	// The parent directory remains private to the trusted UI, while the
	// particular socket is mounted into just this DynamicUser's namespace.
	// The backend prepares its own one, on which the agent cannot write.
	if info.Mode().Perm() != 0666 {
		if err := os.Chmod(notesFDPath(socketFile), 0666); err != nil {
			return nil, err
		}
	}
	keep = true
	return socketFile, nil
}

// watchGuestMemory ends a guest before the box runs out of memory. Everything
// it needs is open and in memory beforehand: once memory is short, a page of
// the agent itself may take minutes to come back from the card.
func watchGuestMemory(ctx context.Context, name, unit string, low func()) {
	keepAgentInMemory()
	kill := openGuestKill(ctx, unit)
	if kill == nil {
		return
	}
	defer kill.Close()
	err := memguard.Watch(ctx, func() {
		low()
		_, err := kill.Write([]byte("1"))
		log.Printf("%s ended: the box is running out of memory (%v)", name, err)
	})
	if err != nil {
		log.Printf("%s runs without memory guard: %v", name, err)
	}
}

// openGuestKill waits for the service to start. cgroup.kill takes effect at
// once; systemctl would first have to be loaded.
func openGuestKill(ctx context.Context, unit string) *os.File {
	for ctx.Err() == nil {
		f, err := os.OpenFile(filepath.Join("/sys/fs/cgroup/system.slice", unit, "cgroup.kill"), os.O_WRONLY, 0)
		if err == nil {
			return f
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

var lockAgent sync.Once

// keepAgentInMemory needs LimitMEMLOCK=infinity in the unit. Only what is in
// use gets locked, about 12 MB.
func keepAgentInMemory() {
	lockAgent.Do(func() {
		if err := unix.Mlockall(unix.MCL_CURRENT | unix.MCL_FUTURE | unix.MCL_ONFAULT); err != nil {
			log.Printf("memory guard: agent not locked in memory: %v", err)
		}
	})
}

// The unprivileged backend opens the installed directory, then passes that
// exact object. The root agent cannot be induced to bind a replacement symlink.
func receiveNotesAppRoot(c *net.UnixConn) (*os.File, error) {
	data := make([]byte, 1)
	control := make([]byte, unix.CmsgSpace(4))
	count, oob, flags, _, err := c.ReadMsgUnix(data, control)
	if err != nil {
		return nil, err
	}
	messages, err := unix.ParseSocketControlMessage(control[:oob])
	var fds []int
	for _, message := range messages {
		received, rightsErr := unix.ParseUnixRights(&message)
		if rightsErr == nil {
			fds = append(fds, received...)
		}
	}
	if err != nil || count != 1 || data[0] != 0 || flags&unix.MSG_CTRUNC != 0 || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, errors.New("Lost Notes needs exactly one app-directory descriptor")
	}
	unix.CloseOnExec(fds[0])
	app := os.NewFile(uintptr(fds[0]), "signed-lost-notes")
	info, infoErr := app.Stat()
	target, targetErr := os.Readlink(notesFDPath(app))
	expected := filepath.Join(pluginapps.NotesAppsDir, "installed", pluginapps.NotesID)
	if infoErr != nil || !info.IsDir() || targetErr != nil || target != expected {
		_ = app.Close()
		return nil, errors.New("Lost Notes app directory does not match the catalog installation")
	}
	return app, nil
}

func notesFDPath(f *os.File) string {
	return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd())
}

func watchNotesConnection(ctx context.Context, cancel context.CancelFunc, fd int) {
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLRDHUP}}
	for ctx.Err() == nil {
		n, err := unix.Poll(poll, 350)
		if (err != nil && err != unix.EINTR) || n > 0 {
			cancel()
			return
		}
	}
}
