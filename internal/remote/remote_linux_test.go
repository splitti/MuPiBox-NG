package remote

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const address = "02:11:22:33:44:55"

// Consumer control keys 114, 115 and 164; a gamepad additionally has 304.
const (
	mediaBits   = "1000000000 c000000000000 0"
	gamepadBits = "1000000000000 0 0 0 0"
)

type box struct {
	t        *testing.T
	sys, dev string
}

func newBox(t *testing.T) box {
	return box{t, t.TempDir(), t.TempDir()}
}

func (b box) sysfs(event, uniq, bus, bits string) {
	d := filepath.Join(b.sys, event, "device")
	for name, v := range map[string]string{"uniq": uniq, "name": "Test Remote", "id/bustype": bus, "capabilities/key": bits} {
		p := filepath.Join(d, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
			b.t.Fatal(err)
		}
	}
}

// node creates the device node as a FIFO.
func (b box) node(event string) {
	if err := unix.Mkfifo(filepath.Join(b.dev, event), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// writer connects to a node once the listener has opened it.
func (b box) writer(event string) *os.File {
	var f *os.File
	wait(b.t, "listener opens "+event, func() bool {
		fd, err := unix.Open(filepath.Join(b.dev, event), unix.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			f = os.NewFile(uintptr(fd), event)
		}
		return err == nil
	})
	return f
}

func send(t *testing.T, f *os.File, code uint16, values ...int32) {
	for _, v := range values {
		e := make([]byte, eventSize)
		binary.LittleEndian.PutUint16(e[16:], evKey)
		binary.LittleEndian.PutUint16(e[18:], code)
		binary.LittleEndian.PutUint32(e[20:], uint32(v))
		if _, err := f.Write(e); err != nil {
			t.Fatal(err)
		}
	}
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout: " + what)
		}
	}
}

func next(t *testing.T, ch chan key) key {
	t.Helper()
	select {
	case k := <-ch:
		return k
	case <-time.After(5 * time.Second):
		t.Fatal("no key")
		return key{}
	}
}

func start(t *testing.T, b box, grab func(int) error) (*Listener, chan key) {
	got := make(chan key, 16)
	if grab == nil {
		grab = func(int) error { return nil }
	}
	l, err := Start(Options{Address: address, SysDir: b.sys, DevDir: b.dev, grab: grab, repeatDelay: time.Hour,
		OnKey: func(c uint16, r bool) { got <- key{c, r} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l, got
}

func TestKeysOfTheChosenRemoteAndReconnect(t *testing.T) {
	b := newBox(t)
	b.sysfs("event3", address, "0005", mediaBits)
	b.sysfs("event4", "02:99:99:99:99:99", "0005", mediaBits)
	b.node("event3")
	b.node("event4")
	l, got := start(t, b, nil)
	w := b.writer("event3")
	send(t, w, 164, 1, 0) // release runs nothing
	send(t, w, 115, 1)
	if k := next(t, got); k != (key{164, false}) {
		t.Fatal(k)
	}
	if k := next(t, got); k != (key{115, false}) {
		t.Fatal(k)
	}
	if !l.Status().Connected {
		t.Fatal("not connected")
	}
	if _, err := unix.Open(filepath.Join(b.dev, "event4"), unix.O_WRONLY|unix.O_NONBLOCK, 0); !errors.Is(err, unix.ENXIO) {
		t.Fatal("another device was opened:", err)
	}

	// The remote goes to sleep and comes back under a new number.
	_ = w.Close()
	_ = os.Remove(filepath.Join(b.dev, "event3"))
	_ = os.RemoveAll(filepath.Join(b.sys, "event3"))
	wait(t, "disconnected", func() bool { return !l.Status().Connected })
	b.sysfs("event7", "02:11:22:33:44:55", "0005", mediaBits)
	b.node("event7")
	w = b.writer("event7")
	defer w.Close()
	send(t, w, 114, 1)
	if k := next(t, got); k != (key{114, false}) {
		t.Fatal(k)
	}
}

func TestNodeNotYetReadable(t *testing.T) {
	b := newBox(t)
	b.sysfs("event1", address, "0005", mediaBits)
	b.node("event1")
	var tries atomic.Int32
	l, _ := start(t, b, func(int) error {
		if tries.Add(1) < 3 {
			return unix.EACCES
		}
		return nil
	})
	wait(t, "taken after retries", func() bool { return l.Status() == Status{Connected: true} })
}

func TestFailedGrabRunsNothing(t *testing.T) {
	b := newBox(t)
	b.sysfs("event1", address, "0005", mediaBits)
	b.node("event1")
	l, got := start(t, b, func(int) error { return unix.EBUSY })
	wait(t, "blocked", func() bool { return l.Status() == Status{Blocked: true} })
	if len(got) != 0 {
		t.Fatal("key ran")
	}
}

func TestRepeatsDoNotPileUp(t *testing.T) {
	b := newBox(t)
	b.sysfs("event1", address, "0005", mediaBits)
	b.node("event1")
	release := make(chan struct{})
	var runs atomic.Int32
	l, err := Start(Options{Address: address, SysDir: b.sys, DevDir: b.dev, grab: func(int) error { return nil },
		OnKey: func(uint16, bool) { runs.Add(1); <-release }})
	if err != nil {
		t.Fatal(err)
	}
	w := b.writer("event1")
	send(t, w, 115, 1)
	wait(t, "first press", func() bool { return runs.Load() == 1 })
	for range 50 {
		send(t, w, 115, 2)
	}
	_ = w.Close() // disconnect while held
	wait(t, "disconnected", func() bool { return !l.Status().Connected })
	close(release)
	l.Close()
	if n := runs.Load(); n != 1 {
		t.Fatal("repeats queued:", n)
	}
}

func TestLearnTakesThePressWithoutRunningIt(t *testing.T) {
	b := newBox(t)
	b.sysfs("event1", address, "0005", mediaBits)
	b.node("event1")
	l, got := start(t, b, nil)
	w := b.writer("event1")
	defer w.Close()
	code := make(chan uint16, 1)
	go func() { c, _ := l.Learn(context.Background()); code <- c }()
	wait(t, "learning", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.learner != nil })
	if _, err := l.Learn(context.Background()); err == nil {
		t.Fatal("second learner accepted")
	}
	send(t, w, 164, 1, 2, 2, 0) // held while being learned
	if c := <-code; c != 164 {
		t.Fatal(c)
	}
	send(t, w, 114, 1)
	if k := next(t, got); k.code != 114 {
		t.Fatal("learned key ran:", k)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := l.Learn(ctx); err == nil {
		t.Fatal("no timeout")
	}
}

func TestDevicesLeavesOutControllersAndCables(t *testing.T) {
	b := newBox(t)
	b.sysfs("event1", address, "0005", mediaBits)
	b.sysfs("event2", address, "0005", mediaBits)
	b.sysfs("event3", "02:00:00:00:00:01", "0005", gamepadBits)
	b.sysfs("event4", "02:00:00:00:00:01", "0005", mediaBits)
	b.sysfs("event5", "usb-1", "0003", mediaBits)
	b.sysfs("event6", "02:00:00:00:00:02", "0005", "0")
	d := Devices(b.sys)
	if len(d) != 1 || d[0] != (Device{Address: address, Name: "Test Remote"}) {
		t.Fatal(d)
	}
}

func TestDeviceDirectoryAppearsLater(t *testing.T) {
	b := newBox(t)
	b.dev = filepath.Join(b.dev, "input")
	l, got := start(t, b, nil)
	b.sysfs("event1", address, "0005", mediaBits)
	if err := os.Mkdir(b.dev, 0o755); err != nil {
		t.Fatal(err)
	}
	b.node("event1")
	w := b.writer("event1") // waits up to 5 s for the retry
	defer w.Close()
	send(t, w, 114, 1)
	if k := next(t, got); k.code != 114 || !l.Status().Connected {
		t.Fatal(k)
	}
}

func TestOwnRepeatStops(t *testing.T) {
	b := newBox(t)
	b.sysfs("event3", address, "0005", mediaBits)
	b.node("event3")
	got := make(chan key, 100)
	l, err := Start(Options{Address: address, SysDir: b.sys, DevDir: b.dev, grab: func(int) error { return nil },
		repeatDelay: 20 * time.Millisecond, repeatPeriod: 5 * time.Millisecond,
		OnKey: func(c uint16, r bool) { got <- key{c, r} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	w := b.writer("event3")
	quiet := func(what string) {
		t.Helper()
		time.Sleep(50 * time.Millisecond)
		for len(got) > 0 {
			<-got
		}
		time.Sleep(100 * time.Millisecond)
		if len(got) > 0 {
			t.Fatal("still repeating after " + what)
		}
	}
	held := func() {
		t.Helper()
		send(t, w, 115, 1)
		if k := next(t, got); k != (key{115, false}) {
			t.Fatal(k)
		}
		if k := next(t, got); k != (key{115, true}) {
			t.Fatal(k)
		}
	}
	held()
	send(t, w, 115, 0)
	quiet("release")

	// A lost release ends at the limit.
	held()
	count := 1
	for {
		select {
		case <-got:
			count++
			continue
		case <-time.After(500 * time.Millisecond):
		}
		break
	}
	if count > maxRepeats {
		t.Fatal("repeats", count)
	}
	send(t, w, 115, 0)

	held()
	_ = w.Close() // the remote disconnects with the key down
	_ = os.Remove(filepath.Join(b.sys, "event3", "device", "uniq"))
	quiet("removal")
	l.Close()
	quiet("close")
}

func TestKernelRepeatIsNotDoubled(t *testing.T) {
	b := newBox(t)
	b.sysfs("event3", address, "0005", mediaBits)
	if err := os.WriteFile(filepath.Join(b.sys, "event3", "device", "capabilities", "ev"), []byte("120013\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.node("event3")
	got := make(chan key, 16)
	l, err := Start(Options{Address: address, SysDir: b.sys, DevDir: b.dev, grab: func(int) error { return nil },
		repeatDelay: 10 * time.Millisecond, repeatPeriod: 5 * time.Millisecond,
		OnKey: func(c uint16, r bool) { got <- key{c, r} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	w := b.writer("event3")
	send(t, w, 115, 1)
	next(t, got)
	time.Sleep(100 * time.Millisecond)
	if len(got) > 0 {
		t.Fatal("repeated although the kernel does")
	}
}
