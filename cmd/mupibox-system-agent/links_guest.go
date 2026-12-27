package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mupibox/internal/qtguest"
)

const linksGuestDir = "/run/mupibox-links-guest"

var linksGuestMu sync.Mutex

// serveLinksGuest runs the browser of the links app until the backend closes
// the connection. The browser is a stranger on the box: its own user, no
// network, no files, no devices, and one socket to the filter in the backend.
func serveLinksGuest(connection net.Conn, id string, page *qtguest.LinkPage) error {
	display, proxy := qtguest.LinksDisplay(id), qtguest.LinksProxy(id)
	if display == "" || page == nil {
		return errors.New("invalid links launch")
	}
	if err := page.Check(); err != nil {
		return err
	}
	c, ok := connection.(*net.UnixConn)
	if !ok {
		return errors.New("links requires local IPC")
	}
	// The page before may still be closing after Back.
	retryUntil := time.Now().Add(3500 * time.Millisecond)
	for !linksGuestMu.TryLock() {
		if time.Now().After(retryUntil) {
			return errors.New("links is already running")
		}
		time.Sleep(45 * time.Millisecond)
	}
	defer linksGuestMu.Unlock()

	displayFile, err := openGuestSocket(c, display)
	if err != nil {
		return err
	}
	defer displayFile.Close()
	proxyFile, err := openGuestSocket(c, proxy)
	if err != nil {
		return err
	}
	defer proxyFile.Close()
	agent, err := trustedFile(qtguest.LinksAgent)
	if err != nil {
		return err
	}
	browser, err := trustedFile(qtguest.LinksBrowserQML)
	if err != nil {
		return err
	}
	settings, err := json.Marshal(page)
	if err != nil {
		return err
	}

	f, err := c.File()
	if err != nil {
		return err
	}
	defer f.Close()
	_ = connection.SetDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()

	unit := "mupi-links-guest-" + id + ".service"
	var low atomic.Bool
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", linksGuestArguments(unit, notesFDPath(displayFile), notesFDPath(proxyFile), agent, browser)...)
	// The address goes through a pipe: command lines and unit names end up in
	// the journal, and nobody needs to read there what a child has opened.
	cmd.Stdin = bytes.NewReader(settings)
	if err := json.NewEncoder(c).Encode(response{OK: true}); err != nil {
		return nil
	}
	go watchNotesConnection(ctx, cancel, int(f.Fd()))
	go watchGuestMemory(ctx, "Links", unit, func() { low.Store(true) })
	defer func() {
		stop, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = exec.CommandContext(stop, "/usr/bin/systemctl", "stop", unit).Run()
	}()
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil
	}
	reason := "ended"
	if low.Load() {
		reason = "memory"
	} else if err != nil {
		log.Printf("Links browser exited: %v", err)
		reason = "failed"
	}
	_ = connection.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = json.NewEncoder(c).Encode(response{Error: reason})
	return nil
}

func linksGuestArguments(unit, display, proxy, agent, browser string) []string {
	args := []string{"--quiet", "--wait", "--collect", "--pipe", "--unit=" + unit, "--description=MuPiBox links browser"}
	for _, property := range []string{
		"DynamicUser=yes", "PrivateNetwork=yes", "PrivateDevices=yes", "PrivateIPC=yes",
		"ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "ProtectProc=invisible",
		"NoNewPrivileges=yes", "CapabilityBoundingSet=", "RestrictSUIDSGID=yes", "LockPersonality=yes", "RestrictRealtime=yes",
		"ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
		// AF_INET only reaches the loopback of its own empty network.
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_NETLINK",
		"OOMScoreAdjust=1000", "TasksMax=200", "CPUQuota=300%", "Nice=5",
		"RuntimeMaxSec=4h", "TimeoutStopSec=2s", "StandardError=null",
		"BindsTo=mupibox-ui.service mupibox-system-agent.service mupibox-ng.service",
		"After=mupibox-ui.service mupibox-system-agent.service mupibox-ng.service",
		// Nothing of the box is visible but programs, libraries and fonts.
		"TemporaryFileSystem=/run:mode=0755 /etc:ro /var:ro /opt:ro /srv:ro /mnt:ro /media:ro /boot:ro",
		"BindReadOnlyPaths=-/etc/fonts -/etc/ld.so.cache -/etc/ld.so.conf -/etc/ld.so.conf.d -/etc/alternatives -/etc/localtime -/etc/nsswitch.conf -/etc/ssl/certs -/var/cache/fontconfig",
		"InaccessiblePaths=-/sys/firmware -/usr/local",
		"RuntimeDirectory=mupibox-links-guest", "RuntimeDirectoryMode=0700",
		"BindReadOnlyPaths=" + agent + ":" + linksGuestDir + "/agent",
		"BindReadOnlyPaths=" + browser + ":" + linksGuestDir + "/LinksBrowser.qml",
		"BindPaths=" + display + ":" + linksGuestDir + "/wayland-0",
		"BindPaths=" + proxy + ":" + linksGuestDir + "/proxy",
	} {
		args = append(args, "--property="+property)
	}
	// env, because systemd-run looks for the program outside the new service.
	return append(args, "/usr/bin/env", linksGuestDir+"/agent", "--links-browser")
}

// trustedFile resolves a file of the running release that nobody but root can
// change.
func trustedFile(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("links browser is not installed")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return "", errors.New("links browser is not trusted")
	}
	return resolved, nil
}
