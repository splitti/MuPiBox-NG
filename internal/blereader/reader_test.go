package blereader

import (
	"bufio"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// privateBus runs a bus of its own for one test.
func privateBus(t *testing.T) string {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	cmd := exec.Command(daemon, "--session", "--nofork", "--print-address", "--address=unix:path="+t.TempDir()+"/bus")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

// The decoder against messages that systemd's busctl writes.
func TestDecodesSignalsOfAnotherImplementation(t *testing.T) {
	busctl, err := exec.LookPath("busctl")
	if err != nil {
		t.Skip("no busctl")
	}
	address := privateBus(t)
	b, err := dialBus(address)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	var rule encoder
	rule.string("type='signal',path_namespace='/org/bluez'")
	if _, err := b.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", rule.b); err != nil {
		t.Fatal(err)
	}
	next := func() message {
		for {
			_ = b.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			m, err := b.next()
			if err != nil {
				t.Fatal(err)
			}
			if m.kind == typeError {
				t.Fatal(m.errorName, m.body)
			}
			if m.kind == typeSignal && strings.HasPrefix(m.path, "/org/bluez") {
				return m
			}
			if m.replySerial == 2 {
				return m
			}
		}
	}
	next() // the match is in place
	emit := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(busctl, append([]string{"--address=" + address, "emit", "--"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	data := payload(t, putOneShot)
	bytes := []string{strconv.Itoa(len(data))}
	for _, c := range data {
		bytes = append(bytes, strconv.Itoa(int(c)))
	}
	device := []string{"/org/bluez/hci0/dev_AA", "org.freedesktop.DBus.Properties", "PropertiesChanged", "sa{sv}as",
		"org.bluez.Device1", "2", "RSSI", "n", "-60", "ManufacturerData", "a{qv}", "2", "76", "ay", "1", "9", "65535", "ay"}
	emit(append(append(device, bytes...), "0")...)
	if got := manufacturerData(next()); !reflect.DeepEqual(got, data) {
		t.Fatalf("%x", got)
	}
	added := []string{"/org/bluez/hci0", "org.freedesktop.DBus.ObjectManager", "InterfacesAdded", "oa{sa{sv}}",
		"/org/bluez/hci0/dev_BB", "2", "org.freedesktop.DBus.Introspectable", "0",
		"org.bluez.Device1", "3", "Address", "s", "AA:BB:CC:DD:EE:FF", "UUIDs", "as", "1", "x", "ManufacturerData", "a{qv}", "1", "65535", "ay"}
	emit(append(added, bytes...)...)
	if got := manufacturerData(next()); !reflect.DeepEqual(got, data) {
		t.Fatalf("%x", got)
	}
	emit("/org/bluez/hci0", "org.freedesktop.DBus.Properties", "PropertiesChanged", "sa{sv}as", "org.bluez.Adapter1", "1", "Powered", "b", "false", "0")
	if powered, ok := adapterPowered(next()); !ok || powered {
		t.Fatal("powered")
	}
}

// fakeBlueZ owns org.bluez on the private bus, answers the calls and can say
// that it found something.
type fakeBlueZ struct {
	b     *bus
	calls chan message
}

func (f *fakeBlueZ) send(kind byte, fields encoder, body []byte) {
	f.b.mu.Lock()
	defer f.b.mu.Unlock()
	f.b.serial++
	out := encoder{b: []byte{'l', kind, 1, 1}}
	out.uint32(uint32(len(body)))
	out.uint32(f.b.serial)
	out.uint32(uint32(len(fields.b)))
	out.b = append(out.b, fields.b...)
	out.align(8)
	_ = f.b.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)) // call left one behind
	_, _ = f.b.conn.Write(append(out.b, body...))
}

func (f *fakeBlueZ) reply(m message, errorName string) {
	var fields encoder
	kind := byte(typeReturn)
	if errorName != "" {
		kind = typeError
		fields.field(4, "s", errorName)
	}
	fields.align(8)
	fields.b = append(fields.b, 5)
	fields.signature("u")
	fields.uint32(m.serial)
	fields.field(6, "s", m.sender)
	f.send(kind, fields, nil)
}

// found sends PropertiesChanged of a device with this manufacturer data.
func (f *fakeBlueZ) found(data []byte) {
	var inner encoder // one {qv} entry: 65535 -> ay
	inner.b = append(inner.b, 0xFF, 0xFF)
	inner.signature("ay")
	inner.uint32(uint32(len(data)))
	inner.b = append(inner.b, data...)
	var body encoder
	body.string("org.bluez.Device1")
	body.uint32(0) // length of a{sv}, set below
	at := len(body.b) - 4
	body.align(8)
	start := len(body.b)
	body.string("ManufacturerData")
	body.signature("a{qv}")
	body.uint32(uint32(len(inner.b)))
	body.align(8)
	body.b = append(body.b, inner.b...)
	n := len(body.b) - start
	body.b[at], body.b[at+1] = byte(n), byte(n>>8)
	body.uint32(0) // no invalidated properties
	var fields encoder
	fields.field(1, "o", "/org/bluez/hci0/dev_AA")
	fields.field(2, "s", "org.freedesktop.DBus.Properties")
	fields.field(3, "s", "PropertiesChanged")
	fields.field(8, "g", "sa{sv}as")
	f.send(typeSignal, fields, body.b)
}

func newFakeBlueZ(t *testing.T, address string) *fakeBlueZ {
	b, err := dialBus(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.close)
	var body encoder
	body.string("org.bluez")
	body.uint32(0)
	if _, err := b.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", body.b); err != nil {
		t.Fatal(err)
	}
	f := &fakeBlueZ{b: b, calls: make(chan message, 16)}
	ready := make(chan struct{})
	go func() {
		for {
			m, err := b.next()
			if err != nil {
				return
			}
			switch {
			case m.kind == typeReturn && m.replySerial == 2:
				close(ready)
			case m.kind == typeCall:
				f.calls <- m
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("no name")
	}
	return f
}

func (f *fakeBlueZ) expect(t *testing.T, member string) message {
	t.Helper()
	select {
	case m := <-f.calls:
		if m.member != member {
			t.Fatal("got", m.member, "want", member)
		}
		return m
	case <-time.After(12 * time.Second):
		t.Fatal("no call of", member)
		return message{}
	}
}

func waitState(t *testing.T, r *Reader, listening bool, problem string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s := r.State()
		if s.Listening == listening && s.Problem == problem {
			return
		}
		if time.Now().After(end) {
			t.Fatal(s)
		}
	}
}

func TestReaderSearchesAndReportsCards(t *testing.T) {
	address := privateBus(t)
	f := newFakeBlueZ(t, address)
	r := start(string(testKey), address)
	defer r.Close()

	// Bluetooth off: said so, and tried again.
	filter := f.expect(t, "SetDiscoveryFilter")
	want := map[any]any{"Transport": "le", "DuplicateData": true}
	if len(filter.body) != 1 || !reflect.DeepEqual(filter.body[0], want) {
		t.Fatal(filter.body)
	}
	f.reply(filter, "")
	f.reply(f.expect(t, "StartDiscovery"), "org.bluez.Error.NotReady")
	waitState(t, r, false, "bluetooth")
	f.reply(f.expect(t, "SetDiscoveryFilter"), "")
	f.reply(f.expect(t, "StartDiscovery"), "")
	waitState(t, r, true, "")

	f.found(payload(t, "00")) // not ours
	f.found(payload(t, putPresence))
	f.found(payload(t, putPresence))
	f.found(payload(t, gone))
	event := func() (string, bool) {
		t.Helper()
		select {
		case e := <-r.Events():
			return e.TagUID, e.Removed
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return "", false
		}
	}
	// Nobody asked for removals, so only the card arrives.
	if uid, removed := event(); uid != "04A1B2C3D4E5F6" || removed {
		t.Fatal(uid, removed)
	}
	f.found(payload(t, putICODE))
	if uid, removed := event(); uid != "E004015012345678" || removed {
		t.Fatal(uid, removed)
	}
	if s := r.State(); s.Battery != 100 || s.LastHeard == nil || r.Info().LastTagUID != "E004015012345678" {
		t.Fatal(s, r.Info())
	}
	if r.Info().ReportsRemoval {
		t.Fatal("removals are not wanted")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, open := <-r.Events(); open {
		t.Fatal("events still open")
	}
}

func TestReaderWithoutBus(t *testing.T) {
	r := start(string(testKey), "unix:path=/nonexistent/bus")
	waitState(t, r, false, "bus")
	done := make(chan struct{})
	go func() { _ = r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("does not close")
	}
}
