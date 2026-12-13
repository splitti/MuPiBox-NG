package connectivity

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestWrongKeyEventRequiresExactProfileAndReason(t *testing.T) {
	const event = `<3>CTRL-EVENT-SSID-TEMP-DISABLED id=4 ssid="Example \xc3\xb6" auth_failures=2 duration=29 reason=WRONG_KEY`
	if !isWPAWrongKey(event, "4") {
		t.Fatal("wrong key not recognized")
	}
	for _, bad := range []string{
		`<3>CTRL-EVENT-SSID-TEMP-DISABLED id=3 ssid="Example" auth_failures=2 duration=29 reason=WRONG_KEY`,
		`<3>CTRL-EVENT-SSID-TEMP-DISABLED id=4 ssid="Example" auth_failures=2 duration=29 reason=CONN_FAILED`,
		`<3>CTRL-EVENT-SSID-TEMP-DISABLED id=4 ssid="reason=WRONG_KEY" auth_failures=2 duration=29 reason=NO_SUITABLE_NETWORK`,
		`<3>WPA: 4-Way Handshake failed - pre-shared key may be incorrect`,
	} {
		if isWPAWrongKey(bad, "4") {
			t.Fatalf("false password diagnosis: %s", bad)
		}
	}
}

func TestWPAEventMonitorAndAssociationFailure(t *testing.T) {
	// Short path: Linux sockaddr_un is limited to 108 bytes.
	dir := t.TempDir()
	// TempDir includes a long test name, so use a shorter socket filename.
	addr := &net.UnixAddr{Name: filepath.Join(dir, "wlan0"), Net: "unixgram"}
	server, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(2 * time.Second))
	sent := make(chan error, 1)
	go func() {
		var buf [64]byte
		n, peer, err := server.ReadFromUnix(buf[:])
		if err != nil {
			sent <- err
			return
		}
		if string(buf[:n]) != "ATTACH" {
			sent <- errors.New("expected ATTACH")
			return
		}
		if _, err = server.WriteToUnix([]byte("OK\n"), peer); err != nil {
			sent <- err
			return
		}
		_, err = server.WriteToUnix([]byte(`<3>CTRL-EVENT-SSID-TEMP-DISABLED id=4 ssid="Example" auth_failures=2 duration=29 reason=WRONG_KEY`), peer)
		sent <- err
	}()
	m := &Manager{ControlPath: dir}
	monitor := m.openWPAEventMonitor("wlan0")
	if monitor == nil {
		t.Fatal("monitor did not attach")
	}
	defer monitor.close()
	if err = <-sent; err != nil {
		t.Fatal(err)
	}
	m.Runner = ssidRunner("id=4\nssid=Example\nwpa_state=ASSOCIATING\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = m.waitWPASelection(ctx, "wlan0", "4", "Example", monitor); !errors.Is(err, ErrWiFiWrongKey) {
		t.Fatalf("expected wrong key: %v", err)
	}
}
