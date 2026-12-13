package connectivity

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// ErrWiFiWrongKey is emitted only for an explicit rejection of the staged
// profile. Other association failures must not be presented as bad passwords.
var ErrWiFiWrongKey = errors.New("Wi-Fi password rejected")

var wrongKeyEvent = regexp.MustCompile(`^(?:<[0-9]+>)?CTRL-EVENT-SSID-TEMP-DISABLED id=([0-9]+) ssid=".*" auth_failures=[0-9]+ duration=[0-9]+ reason=WRONG_KEY\s*$`)

func isWPAWrongKey(event, id string) bool {
	match := wrongKeyEvent.FindStringSubmatch(event)
	return len(match) == 2 && match[1] == id
}

type wpaEventMonitor struct {
	conn *net.UnixConn
	dir  string
}

// Attach before selecting the staged profile so even immediate failures are
// observed. If the socket is unavailable, normal association/rollback remains
// the fallback; no unverified authentication diagnosis is made.
func (m *Manager) openWPAEventMonitor(iface string) *wpaEventMonitor {
	if _, ok := m.runner().(ExecRunner); !ok {
		return nil
	}
	dir, err := os.MkdirTemp("", "mupi-wpa-")
	if err != nil {
		return nil
	}
	local := &net.UnixAddr{Name: filepath.Join(dir, "events"), Net: "unixgram"}
	remote := &net.UnixAddr{Name: filepath.Join(m.controlPath(), iface), Net: "unixgram"}
	conn, err := net.DialUnix("unixgram", local, remote)
	if err != nil {
		os.RemoveAll(dir)
		return nil
	}
	monitor := &wpaEventMonitor{conn: conn, dir: dir}
	_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err = conn.Write([]byte("ATTACH")); err != nil {
		monitor.close()
		return nil
	}
	var buf [4096]byte
	n, err := conn.Read(buf[:])
	if err != nil || string(buf[:n]) != "OK\n" {
		monitor.close()
		return nil
	}
	return monitor
}

func (m *wpaEventMonitor) close() {
	if m == nil {
		return
	}
	_ = m.conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
	_, _ = m.conn.Write([]byte("DETACH"))
	_ = m.conn.Close()
	_ = os.RemoveAll(m.dir)
}

func (m *wpaEventMonitor) wrongKey(id string) bool {
	if m == nil {
		return false
	}
	_ = m.conn.SetReadDeadline(time.Now().Add(5 * time.Millisecond))
	var buf [4096]byte
	for i := 0; i < 32; i++ {
		n, err := m.conn.Read(buf[:])
		if err != nil {
			return false
		}
		if isWPAWrongKey(string(buf[:n]), id) {
			return true
		}
	}
	return false
}
