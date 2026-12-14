package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
)

// A browser terminal is intentionally local to the existing, non-root
// MuPiBox server. There is NO SSH daemon, root agent, sudo bridge, or shell
// endpoint reachable without a configured Admin password and login cookie.
// "Advanced mode" also gates the UI, but is not treated as authorization.
const (
	browserTerminalLifetime     = 30 * time.Minute
	browserTerminalIdle         = 10 * time.Minute
	browserTerminalMessageLimit = 4096
	browserTerminalProfile      = "/usr/local/share/mupibox-ng/shell-init.bash"
)

// The browser terminal never loads arbitrary user startup scripts. It may
// load the same MuPiBox console helper as root/dietpi, but only when that
// helper is a regular file installed by root and not writable by others.
// If the helper is missing or unsafe, retain the isolated Bash fallback.
func browserTerminalBashArgs(profile string) []string {
	info, err := os.Lstat(profile)
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0022 == 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid == 0 {
			return []string{"--noprofile", "--rcfile", profile, "-i"}
		}
	}
	return []string{"--noprofile", "--norc", "-i"}
}

func sameOriginBrowserTerminal(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host != r.Host || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return u.Scheme == scheme
}

func openAdminPTY(cols, rows uint16) (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *os.File, error) { _ = master.Close(); return nil, nil, err }
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return fail(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		return fail(err)
	}
	// The PTY slave MUST be opened with O_NOCTTY. Without it a systemd
	// service (often a session leader) acquires the terminal as its own
	// controlling TTY. Closing the short-lived preflight PTY then delivers
	// SIGHUP to the *entire MuPiBox backend*. With a controlling TTY already
	// owned by the parent, a child Setsid+Setctty also fails with EPERM.
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fail(err)
	}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows}); err != nil {
		_ = slave.Close()
		return fail(err)
	}
	return master, slave, nil
}

func terminalSize(cols, rows int) (uint16, uint16) {
	if cols < 20 {
		cols = 20
	}
	if cols > 240 {
		cols = 240
	}
	if rows < 8 {
		rows = 8
	}
	if rows > 90 {
		rows = 90
	}
	// Both bounds are explicit before the narrowing conversion.
	return uint16(cols), uint16(rows)
}

// The browser reports its measured grid before the WebSocket upgrade.
// Initialize the PTY at that size so Bash and ncurses never start as 80x24
// and redraw during their first frame. Omitted values preserve legacy mode.
func initialBrowserTerminalSize(r *http.Request) (uint16, uint16) {
	cols, rows := 80, 24
	if v, err := strconv.Atoi(r.URL.Query().Get("cols")); err == nil {
		cols = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("rows")); err == nil {
		rows = v
	}
	return terminalSize(cols, rows)
}

func (a *API) registerAdminTerminalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/system/terminal", a.serveAdminTerminal)
	mux.HandleFunc("GET /api/admin/system/terminal/check", a.checkAdminTerminal)
}

// Terminal diagnostics deliberately exclude cookies, tokens, command input,
// output and other private terminal data. Only lifecycle and error class are
// recorded for troubleshooting the browser handshake.
func terminalLog(r *http.Request, stage string, err error) {
	if err != nil {
		log.Printf("admin-terminal: %s: %v", stage, err)
	} else {
		log.Printf("admin-terminal: %s", stage)
	}
}
func (a *API) terminalAuthorized(w http.ResponseWriter, r *http.Request, requireOrigin bool) bool {
	if !a.requireAdminProtected(w, r) {
		terminalLog(r, "admin password required", nil)
		return false
	}
	if !a.adminAuthenticated(r) || bearerToken(r) != "" {
		terminalLog(r, "admin login required", nil)
		problem(w, http.StatusUnauthorized, errors.New("Admin login required for the terminal"))
		return false
	}
	if requireOrigin && !sameOriginBrowserTerminal(r) {
		terminalLog(r, "same-origin check failed", nil)
		problem(w, http.StatusForbidden, errors.New("terminal requires same-origin browser access"))
		return false
	}
	if r.URL.Query().Get("expert") != "1" {
		terminalLog(r, "advanced mode required", nil)
		problem(w, http.StatusForbidden, errors.New("enable Advanced mode before opening the terminal"))
		return false
	}
	if os.Geteuid() == 0 {
		problem(w, http.StatusServiceUnavailable, errors.New("terminal disabled when the MuPiBox server runs as root"))
		return false
	}
	account, err := user.Current()
	if err != nil || account.Username != "mupibox" {
		problem(w, http.StatusServiceUnavailable, errors.New("terminal requires the mupibox service user"))
		return false
	}
	return true
}

func (a *API) checkAdminTerminal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.terminalAuthorized(w, r, false) {
		return
	}
	a.terminalMu.Lock()
	busy := a.terminalActive
	a.terminalMu.Unlock()
	if busy {
		problem(w, http.StatusConflict, errors.New("a terminal session is already open"))
		return
	}
	master, slave, err := openAdminPTY(80, 24)
	if err != nil {
		terminalLog(r, "preflight PTY failed", err)
		problem(w, http.StatusServiceUnavailable, fmt.Errorf("PTY not available: %w", err))
		return
	}
	_ = slave.Close()
	_ = master.Close()
	terminalLog(r, "preflight ready", nil)
	jsonResponse(w, http.StatusOK, map[string]any{"ready": true, "user": "mupibox"})
}

func (a *API) serveAdminTerminal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.terminalAuthorized(w, r, true) {
		return
	}
	a.terminalMu.Lock()
	if a.terminalActive {
		a.terminalMu.Unlock()
		terminalLog(r, "already active", nil)
		problem(w, http.StatusConflict, errors.New("another browser terminal session is already active"))
		return
	}
	a.terminalActive = true
	a.terminalMu.Unlock()
	defer func() { a.terminalMu.Lock(); a.terminalActive = false; a.terminalMu.Unlock() }()

	cols, rows := initialBrowserTerminalSize(r)
	master, slave, err := openAdminPTY(cols, rows)
	if err != nil {
		terminalLog(r, "PTY open failed", err)
		problem(w, 500, fmt.Errorf("PTY unavailable: %w", err))
		return
	}
	defer master.Close()
	defer slave.Close()

	ctx, cancel := context.WithTimeout(r.Context(), browserTerminalLifetime)
	defer cancel()
	cmd := exec.Command("/bin/bash", browserTerminalBashArgs(browserTerminalProfile)...)
	cmd.Dir = "/var/lib/mupibox-ng"
	cmd.Env = []string{
		"HOME=/var/lib/mupibox-ng", "USER=mupibox", "LOGNAME=mupibox",
		"SHELL=/bin/bash", "TERM=xterm-256color", "COLORTERM=truecolor", "LANG=C.UTF-8",
		"PATH=/usr/local/bin:/usr/bin:/bin", "HISTFILE=/dev/null",
	}
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		terminalLog(r, "shell start failed", err)
		problem(w, 500, fmt.Errorf("could not start shell: %w", err))
		return
	}
	// Kill the *whole PTY session* on browser disconnect. Do not leave a shell
	// process or its children behind after closing the Admin page.
	defer func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()
	_ = slave.Close()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		terminalLog(r, "WebSocket handshake failed", err)
		return
	}
	terminalLog(r, "WebSocket connected", nil)
	defer conn.CloseNow()
	conn.SetReadLimit(browserTerminalMessageLimit)
	// The PTY is a raw byte stream. xterm.js receives bytes through binary
	// websocket frames; client input uses binary, resizing uses small JSON text.
	streamErr := make(chan error, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				writeCtx, stop := context.WithTimeout(ctx, 12*time.Second)
				writeErr := conn.Write(writeCtx, websocket.MessageBinary, buf[:n])
				stop()
				if writeErr != nil {
					streamErr <- writeErr
					return
				}
			}
			if err != nil {
				cancel()
				streamErr <- err
				return
			}
		}
	}()
	for {
		readCtx, stop := context.WithTimeout(ctx, browserTerminalIdle)
		kind, payload, readErr := conn.Read(readCtx)
		stop()
		if readErr != nil {
			terminalLog(r, "WebSocket read closed", readErr)
			break
		}
		if kind == websocket.MessageBinary {
			if len(payload) > 0 {
				if _, err := master.Write(payload); err != nil {
					break
				}
			}
		} else if kind == websocket.MessageText {
			var msg struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if len(payload) > 128 {
				break
			}
			if err := json.Unmarshal(payload, &msg); err != nil || msg.Type != "resize" {
				break
			}
			c, r := terminalSize(msg.Cols, msg.Rows)
			_ = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: c, Row: r})
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGWINCH)
			}
		} else {
			break
		}
		select {
		case <-streamErr:
			return
		case <-ctx.Done():
			return
		default:
		}
	}
}
