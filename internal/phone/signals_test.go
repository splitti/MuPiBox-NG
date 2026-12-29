package phone

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The real dbus-monitor on a bus of its own, fed by systemd's busctl.
func TestAdvertisementsDoNotCountAsChanges(t *testing.T) {
	tools := map[string]string{}
	for _, name := range []string{"dbus-daemon", "dbus-monitor", "busctl"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skip("no " + name)
		}
		tools[name] = path
	}
	run := func(name string, args ...string) *bufio.Reader {
		cmd := exec.Command(tools[name], args...)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return bufio.NewReader(out)
	}
	line, err := run("dbus-daemon", "--session", "--nofork", "--print-address", "--address=unix:path="+t.TempDir()+"/bus").ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	address := strings.TrimSpace(line)
	out := run("dbus-monitor", "--address", address, "type='signal',path_namespace='/org/bluez'")
	read, write := io.Pipe()
	go func() { _, _ = io.Copy(write, out) }()
	changes := make(chan struct{}, 100)
	go readSignals(read, func() { changes <- struct{}{} })
	time.Sleep(500 * time.Millisecond)

	emit := func(args ...string) {
		cmd := exec.Command(tools["busctl"], append([]string{"--address=" + address, "emit", "--", "/org/bluez/hci0/dev_AA"}, args...)...)
		cmd.Env = os.Environ()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	count := func() int {
		n := 0
		for {
			select {
			case <-changes:
				n++
			case <-time.After(400 * time.Millisecond):
				return n
			}
		}
	}
	count() // what the monitor says about itself
	changed := func(iface string, rest ...string) {
		emit(append([]string{"org.freedesktop.DBus.Properties", "PropertiesChanged", "sa{sv}as", iface}, rest...)...)
	}
	for _, c := range []struct {
		name string
		send func()
		want int
	}{
		{"signal strength", func() { changed("org.bluez.Device1", "1", "RSSI", "n", "-60", "0") }, 0},
		{"advertisement", func() {
			changed("org.bluez.Device1", "2", "ManufacturerData", "a{qv}", "1", "65535", "ay", "3", "1", "2", "3",
				"ServiceData", "a{sv}", "1", "0000feaa", "ay", "2", "65", "66", "0")
		}, 0},
		{"strength dropped", func() { changed("org.bluez.Device1", "0", "1", "RSSI") }, 0},
		{"connected", func() { changed("org.bluez.Device1", "2", "RSSI", "n", "-50", "Connected", "b", "true", "0") }, 1},
		{"services", func() { changed("org.bluez.Device1", "1", "UUIDs", "as", "1", "x", "0") }, 1},
		{"name dropped", func() { changed("org.bluez.Device1", "0", "1", "Name") }, 1},
		{"player", func() { changed("org.bluez.MediaPlayer1", "1", "Status", "s", "playing", "0") }, 1},
		{"removed", func() {
			emit("org.freedesktop.DBus.ObjectManager", "InterfacesRemoved", "oas", "/org/bluez/hci0/dev_AA", "1", "org.bluez.Device1")
		}, 1},
	} {
		c.send()
		if got := count(); got != c.want {
			t.Error(c.name, "counted", got, "want", c.want)
		}
	}
}
