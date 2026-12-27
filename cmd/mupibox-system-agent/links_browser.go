package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"mupibox/internal/qtguest"
)

const linksBridge = "127.0.0.1:3128"

// Chromium only speaks to proxies over TCP. Everything goes to the bridge,
// also requests for the box itself, and nothing is sent past it.
const linksChromiumFlags = "--proxy-server=http://" + linksBridge + " --proxy-bypass-list=<-loopback> " +
	"--force-webrtc-ip-handling-policy=disable_non_proxied_udp --disable-quic --disable-background-networking " +
	"--renderer-process-limit=1 --disable-gpu"

// runLinksBrowser is what runs inside the isolated service: it passes the
// loopback port on to the filter and starts the browser window.
func runLinksBrowser(settings io.Reader) error {
	var page qtguest.LinkPage
	d := json.NewDecoder(io.LimitReader(settings, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(&page); err != nil {
		return errors.New("invalid page settings")
	}
	if err := page.Check(); err != nil {
		return err
	}
	start := filepath.Join(linksGuestDir, "Start.qml")
	if err := os.WriteFile(start, linksStartQML(page), 0o600); err != nil {
		return err
	}
	l, err := net.Listen("tcp", linksBridge)
	if err != nil {
		return err
	}
	defer l.Close()
	go bridgeToFilter(l, filepath.Join(linksGuestDir, "proxy"))

	cmd := exec.Command(qtguest.QMLScene, start)
	cmd.Env = append(linksEnvironment(page.Language), "QTWEBENGINE_CHROMIUM_FLAGS="+linksChromiumFlags)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	go func() { <-stop; _ = cmd.Process.Kill() }()
	return cmd.Wait()
}

// linksEnvironment passes nothing on: systemd puts identifiers of the box in.
func linksEnvironment(language string) []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=" + linksGuestDir, "TMPDIR=/tmp", "XDG_RUNTIME_DIR=" + linksGuestDir, "WAYLAND_DISPLAY=wayland-0",
		"LANG=C.UTF-8", "LANGUAGE=" + language, "QT_QPA_PLATFORM=wayland", "QT_QUICK_BACKEND=software", "QT_WAYLAND_DISABLE_WINDOWDECORATION=1"}
}

// linksStartQML hands the settings to the browser page. JSON strings are
// valid JavaScript strings, so nothing in them can become code.
func linksStartQML(page qtguest.LinkPage) []byte {
	quote := func(v any) string {
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	return []byte(strings.Join([]string{"import QtQuick", "LinksBrowser {",
		"    startUrl: " + quote(page.URL),
		"    pageHosts: " + quote(page.PageHosts),
		"    language: " + quote(page.Language), "}", ""}, "\n"))
}

func bridgeToFilter(l net.Listener, socket string) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			filter, err := net.Dial("unix", socket)
			if err != nil {
				return
			}
			defer filter.Close()
			done := make(chan struct{})
			go func() {
				_, _ = io.Copy(filter, c)
				_ = filter.(*net.UnixConn).CloseWrite()
				close(done)
			}()
			_, _ = io.Copy(c, filter)
			_ = c.Close()
			<-done
		}()
	}
}
